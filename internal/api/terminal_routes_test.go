package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

// stubTerminals records what the routes hand the manager, and refuses an
// input past the manager's own limit as the real one does.
type stubTerminals struct {
	inputs []terminal.Input
	opened []terminal.OpenRequest
}

func (s *stubTerminals) Open(_ context.Context, req terminal.OpenRequest) (terminal.View, error) {
	s.opened = append(s.opened, req)
	return terminal.View{}, nil
}
func (s *stubTerminals) Watch(string, string) (*terminal.Watcher, error) {
	return nil, terminal.ErrNotFound
}
func (s *stubTerminals) Resize(string, string, int, int) error { return nil }
func (s *stubTerminals) Close(string, string) error            { return nil }
func (s *stubTerminals) List(string) []terminal.Listed         { return nil }
func (s *stubTerminals) Input(_, owner string, in terminal.Input) error {
	if owner != operator.ID {
		return terminal.ErrNotFound
	}
	if len(in.Line) > terminal.MaxInput || len(in.Text) > terminal.MaxInput {
		return terminal.ErrBacklog
	}
	s.inputs = append(s.inputs, terminal.Input{Line: bytes.Clone(in.Line), Text: bytes.Clone(in.Text), Key: in.Key})
	return nil
}

const testTID = "0123456789abcdef01234567"

func terminalMux(s *stubTerminals) http.Handler {
	return Build(MuxAPI, stubGate{session: true, origin: true, host: true},
		TerminalRoutes{Terminals: s, Clock: sys.RealClock{}}.Handlers())
}

func postInput(t *testing.T, h http.Handler, query string, body []byte) (int, string) {
	t.Helper()
	r := httptest.NewRequest("POST", "/api/terminals/"+testTID+"/input"+query, bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var env errorEnvelope
	json.Unmarshal(w.Body.Bytes(), &env)
	return w.Code, env.Error.Code
}

// The input body's three bands: up to the manager's limit it reaches the
// manager whole; past the manager's limit but within the route's read
// bound the manager refuses it (503 terminal_backlog); past the route's
// bound the route refuses it (400) and the manager never sees it. The
// control is the first band, exactly at the limit.
func TestTerminalInputBands(t *testing.T) {
	s := &stubTerminals{}
	h := terminalMux(s)
	atLimit := bytes.Repeat([]byte("a"), terminal.MaxInput)
	if code, _ := postInput(t, h, "?type=text", atLimit); code != http.StatusNoContent {
		t.Fatalf("at the limit = %d", code)
	}
	if len(s.inputs) != 1 || !bytes.Equal(s.inputs[0].Text, atLimit) {
		t.Fatalf("control: the manager got %d inputs", len(s.inputs))
	}
	over := bytes.Repeat([]byte("b"), terminal.MaxInput+1)
	if code, c := postInput(t, h, "?type=line", over); code != http.StatusServiceUnavailable || c != CodeTerminalBacklog {
		t.Errorf("past the manager's limit = %d %q; want 503 terminal_backlog", code, c)
	}
	past := bytes.Repeat([]byte("c"), maxInputBody+1)
	if code, c := postInput(t, h, "?type=text", past); code != http.StatusBadRequest || c != CodeBadRequest {
		t.Errorf("past the route's bound = %d %q; want 400", code, c)
	}
	if len(s.inputs) != 1 {
		t.Errorf("the manager got %d inputs; want the control's alone", len(s.inputs))
	}
	// An empty line is Enter alone, and a key carries no body.
	if code, _ := postInput(t, h, "?type=line", nil); code != http.StatusNoContent || s.inputs[1].Line == nil || len(s.inputs[1].Line) != 0 {
		t.Errorf("an empty line = %d %+v", code, s.inputs[1:])
	}
	if code, _ := postInput(t, h, "?key=enter", []byte("x")); code != http.StatusBadRequest {
		t.Errorf("a key with a body = %d", code)
	}
}

// readBounded fills one buffer: what it returns is a prefix of the buffer
// the caller wipes, never a copy made by growing a slice.
func TestReadBoundedReturnsItsBuffer(t *testing.T) {
	body, buf, err := readBounded(strings.NewReader("typed"))
	if err != nil || string(body) != "typed" || len(buf) != maxInputBody+1 || &body[0] != &buf[0] {
		t.Fatalf("body %q, buf %d, err %v", body, len(buf), err)
	}
	if _, _, err := readBounded(bytes.NewReader(make([]byte, maxInputBody+1))); err == nil {
		t.Error("a body that fills the buffer was read whole")
	}
}
