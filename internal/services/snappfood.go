package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"example.com/jarvis/internal/permissions"
)

const foodEndpoint = "https://snappfood.ir/search/api/v5/search"

type foodQuery struct {
	Query     string
	Lat, Long string
}

func (q foodQuery) target() string {
	return fmt.Sprintf("Snappfood dish search at snappfood.ir\nDish: %q\nSend location: %s, %s\nShare dish listings with Codex to compare options.", q.Query, q.Lat, q.Long)
}

func (f *WebFlow) RequestFood(userID int64, dish string, lat, long float64) (permissions.Request, error) {
	if f.gate == nil || f.foodClient == nil {
		return permissions.Request{}, errors.New("food search unavailable")
	}
	dish = strings.TrimSpace(dish)
	if !(lat >= 24 && lat <= 40 && long >= 44 && long <= 64) {
		return permissions.Request{}, errors.New("share a location in Iran first")
	}
	if utf8.RuneCountInString(dish) < 2 || utf8.RuneCountInString(dish) > 100 || strings.IndexFunc(dish, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && !strings.ContainsRune(" -‌", r)
	}) >= 0 {
		return permissions.Request{}, errors.New("enter a short dish name, for example /food پیتزا")
	}
	q := foodQuery{dish, fmt.Sprintf("%.5f", lat), fmt.Sprintf("%.5f", long)}
	request, err := f.gate.Create(userID, []permissions.Action{permissions.SearchFood, permissions.NetworkAccess}, q.target())
	if err != nil {
		return permissions.Request{}, err
	}
	f.remember(request, webTask{kind: "food", food: q})
	return request, nil
}

func (f *WebFlow) searchFood(ctx context.Context, userID int64, id string, q foodQuery) (string, error) {
	values := url.Values{
		"client": {"PWA"}, "optionalClient": {"PWA"}, "deviceType": {"PWA"}, "appVersion": {"6.0.0"},
		"lat": {q.Lat}, "long": {q.Long}, "query": {q.Query}, "page": {"0"}, "page_size": {"30"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, foodEndpoint+"?"+values.Encode(), nil)
	if err != nil {
		return "", errors.New("invalid Snappfood request")
	}
	req.Header.Set("Accept", "application/json")
	if err := f.gate.Consume(userID, id, []permissions.Action{permissions.SearchFood, permissions.NetworkAccess}, q.target()); err != nil {
		return "", err
	}
	resp, err := f.foodClient.Do(req)
	if err != nil {
		return "", errors.New("could not reach Snappfood directly")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Snappfood returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil || len(body) > maxPageBytes {
		return "", errors.New("incomplete Snappfood response")
	}
	return foodResults(body)
}

func newFoodClient() *http.Client {
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: publicDialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func foodResults(body []byte) (string, error) {
	var response struct {
		Data struct {
			Products struct {
				Items []struct {
					Title  string
					Price  *int `json:"priceAfterDiscount"`
					Vendor struct {
						Title   string
						Open    bool `json:"is_open"`
						Minimum int  `json:"minOrder"`
						Fee     *int `json:"delivery_fee"`
					}
				}
			} `json:"product_variations"`
		}
	}
	if json.Unmarshal(body, &response) != nil || response.Data.Products.Items == nil {
		return "", errors.New("unrecognized Snappfood response")
	}
	var out strings.Builder
	out.WriteString("Snappfood · open restaurants · prices in toman (excluding fees)")
	count := 0
	for _, item := range response.Data.Products.Items {
		if !item.Vendor.Open || item.Price == nil {
			continue
		}
		fmt.Fprintf(&out, "\n\n%s — %s\nDish %d · minimum %d", item.Title, item.Vendor.Title, *item.Price, item.Vendor.Minimum)
		if fee := item.Vendor.Fee; fee != nil && *fee >= 0 {
			out.WriteString(" · delivery " + strconv.Itoa(*fee))
		}
		count++
		if count == 15 {
			break
		}
	}
	if count == 0 {
		return "No open restaurants in the first Snappfood matches. Try another dish.", nil
	}
	return out.String(), nil
}
