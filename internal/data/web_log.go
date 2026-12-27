package data

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// WebLog keeps website content and approval events out of model history.
type WebLog struct {
	Path string
	mu   sync.Mutex
}

func (l *WebLog) Record(requestID, event, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(l.Path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(file).Encode(map[string]string{
		"time": time.Now().Format(time.RFC3339Nano), "request_id": requestID,
		"event": event, "text": text,
	})
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
