package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"example.com/jarvis/internal/data"
)

const isolatedCodexThread = `{"id":1,"result":{"isolatedDynamicTools":true,"instructionSources":[],"thread":{"id":"thread-1","ephemeral":true,"environments":[]}}}`

func TestCodexTurn(t *testing.T) {
	server := strings.NewReader(strings.Join([]string{
		`{"id":0,"result":{}}`,
		isolatedCodexThread,
		`{"id":2,"result":{"turn":{"id":"turn-1"}}}`,
		`{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"Hello"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}`,
	}, "\n"))
	var requests bytes.Buffer
	response, err := newCodexSession(&requests, server).turn("Hi")
	if err != nil || response != "Hello" {
		t.Fatalf("got response %q, error %v", response, err)
	}

	decoder := json.NewDecoder(&requests)
	var messages []map[string]any
	for decoder.More() {
		var message map[string]any
		if err := decoder.Decode(&message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if len(messages) != 4 {
		t.Fatalf("got %d requests, want 4", len(messages))
	}
	params := messages[2]["params"].(map[string]any)
	if params["approvalPolicy"] != "never" || params["isolatedDynamicTools"] != true || params["ephemeral"] != true {
		t.Fatalf("unexpected Codex permissions: %v", params)
	}
	for _, key := range []string{"environments", "dynamicTools"} {
		if values, ok := params[key].([]any); !ok || len(values) != 0 {
			t.Fatalf("expected an empty %s list, got %v", key, params[key])
		}
	}
	turn := messages[3]["params"].(map[string]any)
	input := turn["input"].([]any)[0].(map[string]any)
	if turn["threadId"] != "thread-1" || input["text"] != "Hi" {
		t.Fatalf("unexpected turn request: %v", turn)
	}
}

func TestCodexTurnRejectsInteractiveRequests(t *testing.T) {
	server := strings.NewReader(`{"id":9,"method":"item/commandExecution/requestApproval","params":{}}`)
	_, err := newCodexSession(&bytes.Buffer{}, server).turn("Hi")
	if err == nil || !strings.Contains(err.Error(), "unsupported interactive action") {
		t.Fatalf("expected unsupported-action error, got %v", err)
	}
}

func TestCodexTurnRejectsFailedTurns(t *testing.T) {
	server := strings.NewReader(strings.Join([]string{
		`{"id":0,"result":{}}`,
		isolatedCodexThread,
		`{"id":2,"result":{"turn":{"id":"turn-1"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"failed","error":{"message":"failed"}}}}`,
	}, "\n"))
	_, err := newCodexSession(&bytes.Buffer{}, server).turn("Hi")
	if err == nil || !strings.Contains(err.Error(), "Codex turn failed") {
		t.Fatalf("expected failed-turn error, got %v", err)
	}
}

func TestCodexSessionKeepsConversationBetweenMessages(t *testing.T) {
	server := strings.NewReader(strings.Join([]string{
		`{"id":0,"result":{}}`,
		isolatedCodexThread,
		`{"id":2,"result":{"turn":{"id":"turn-1"}}}`,
		`{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"First answer"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}`,
		`{"id":2,"result":{"turn":{"id":"turn-2"}}}`,
		`{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-2","item":{"type":"agentMessage","text":"Second answer"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-2","status":"completed"}}}`,
	}, "\n"))
	var requests bytes.Buffer
	session := newCodexSession(&requests, server)
	if response, err := session.turn("First message"); err != nil || response != "First answer" {
		t.Fatalf("first turn: got %q, error %v", response, err)
	}
	if response, err := session.turn("Second message"); err != nil || response != "Second answer" {
		t.Fatalf("second turn: got %q, error %v", response, err)
	}

	decoder := json.NewDecoder(&requests)
	var messages []map[string]any
	for decoder.More() {
		var message map[string]any
		if err := decoder.Decode(&message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if len(messages) != 5 {
		t.Fatalf("got %d requests, want 5", len(messages))
	}
	second := messages[4]["params"].(map[string]any)
	input := second["input"].([]any)[0].(map[string]any)
	if messages[4]["method"] != "turn/start" || second["threadId"] != "thread-1" || input["text"] != "Second message" {
		t.Fatalf("unexpected second turn: %v", messages[4])
	}
}

func TestCodexSessionRestoresJarvisHistory(t *testing.T) {
	server := strings.NewReader(strings.Join([]string{
		`{"id":0,"result":{}}`,
		isolatedCodexThread,
		`{"id":3,"result":{}}`,
		`{"id":2,"result":{"turn":{"id":"turn-1"}}}`,
		`{"method":"item/completed","params":{"threadId":"thread-1","turnId":"turn-1","item":{"type":"agentMessage","text":"Welcome back"}}}`,
		`{"method":"turn/completed","params":{"threadId":"thread-1","turn":{"id":"turn-1","status":"completed"}}}`,
	}, "\n"))
	var requests bytes.Buffer
	session := newCodexSession(&requests, server)
	session.history = []data.Message{
		{Role: data.UserRole, Content: "Earlier question"},
		{Role: data.AssistantRole, Content: "Earlier answer"},
	}
	if response, err := session.turn("New question"); err != nil || response != "Welcome back" {
		t.Fatalf("got %q, error %v", response, err)
	}
	decoder := json.NewDecoder(&requests)
	var messages []map[string]any
	for decoder.More() {
		var message map[string]any
		if err := decoder.Decode(&message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if len(messages) != 5 || messages[3]["method"] != "thread/inject_items" {
		t.Fatalf("expected history injection before turn: %v", messages)
	}
	params := messages[3]["params"].(map[string]any)
	items := params["items"].([]any)
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)
	firstContent := first["content"].([]any)[0].(map[string]any)
	secondContent := second["content"].([]any)[0].(map[string]any)
	if first["role"] != "user" || firstContent["type"] != "input_text" || firstContent["text"] != "Earlier question" ||
		second["role"] != "assistant" || secondContent["type"] != "output_text" || secondContent["text"] != "Earlier answer" {
		t.Fatalf("unexpected restored messages: %v", items)
	}
}

type notifyWriter struct {
	io.Writer
	wrote chan struct{}
}

func (w notifyWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	select {
	case w.wrote <- struct{}{}:
	default:
	}
	return n, err
}

func TestCodexCancellationStopsProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestCodexHelperProcess$")
	cmd.Env = append(os.Environ(), "JARVIS_CODEX_TEST_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wrote := make(chan struct{}, 1)
	backend := &Codex{cmd: cmd, stdin: stdin, session: newCodexSession(notifyWriter{stdin, wrote}, stdout)}
	t.Cleanup(func() { _ = backend.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := backend.Generate(ctx, "Hello")
		result <- err
	}()
	select {
	case <-wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("Codex request was not sent")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled Codex request did not stop")
	}
	if _, err := backend.Generate(context.Background(), "Again"); err == nil {
		t.Fatal("expected the cancelled conversation to be closed")
	}
}

func TestCodexDoesNotSendMessagesWithoutConfirmedIsolation(t *testing.T) {
	var requests bytes.Buffer
	server := strings.NewReader("{\"id\":0,\"result\":{}}\n" +
		`{"id":1,"result":{"instructionSources":[],"thread":{"id":"thread-1","ephemeral":true,"environments":[]}}}`)
	session := newCodexSession(&requests, server)
	session.history = []data.Message{{Role: data.UserRole, Content: "Earlier message"}}
	_, err := session.turn("Hello")
	if !errors.Is(err, ErrCodexPermissionsNotConfigured) {
		t.Fatalf("expected unconfirmed-isolation error, got %v", err)
	}
	if strings.Contains(requests.String(), "turn/start") || strings.Contains(requests.String(), "thread/inject_items") {
		t.Fatal("Codex received conversation data without confirming isolation")
	}
}

func TestCodexHelperProcess(t *testing.T) {
	if os.Getenv("JARVIS_CODEX_TEST_HELPER") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
