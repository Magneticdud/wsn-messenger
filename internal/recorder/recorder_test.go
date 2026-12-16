package recorder

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"wsn/internal/waha"
)

func TestMessagePair(t *testing.T) {
	for _, first := range []string{"message", "message.any"} {
		t.Run(first, func(t *testing.T) {
			r := &Recorder{Dir: t.TempDir()}
			ev := waha.Event{Event: first, Session: "a", Payload: json.RawMessage(`{"id":"one","body":"hello"}`), Raw: json.RawMessage(`{}`)}
			original, err := r.Save(ev)
			if err != nil {
				t.Fatal(err)
			}
			ev.Event = "message"
			if first == "message" {
				ev.Event = "message.any"
			}
			path, err := r.Save(ev)
			if err != nil || path != original {
				t.Fatalf("pair: %q %v", path, err)
			}
			path, err = r.Save(ev)
			if err != nil || path == original {
				t.Fatal("third notification suppressed")
			}
			files, err := filepath.Glob(filepath.Join(r.Dir, "*", "*.json"))
			if err != nil || len(files) != 2 {
				t.Fatalf("files: %v, %v", files, err)
			}
		})
	}
}

func TestDistinctMessages(t *testing.T) {
	for _, first := range []string{"message", "message.any"} {
		for _, scenario := range []string{"session", "payload", "missing ID"} {
			t.Run(first+"/"+scenario, func(t *testing.T) {
				r := &Recorder{Dir: t.TempDir()}
				ev := waha.Event{Event: first, Session: "a", Payload: json.RawMessage(`{"id":"one","body":"hello"}`), Raw: json.RawMessage(`{}`)}
				if scenario == "missing ID" {
					ev.Payload = json.RawMessage(`{"body":"hello"}`)
				}
				original, err := r.Save(ev)
				if err != nil {
					t.Fatal(err)
				}
				ev.Event = "message"
				if first == "message" {
					ev.Event = "message.any"
				}
				switch scenario {
				case "session":
					ev.Session = "b"
				case "payload":
					ev.Payload = json.RawMessage(`{"id":"one","body":"changed"}`)
				}
				path, err := r.Save(ev)
				if err != nil || path == original {
					t.Fatalf("distinct notification suppressed: %q, %v", path, err)
				}
				files, err := filepath.Glob(filepath.Join(r.Dir, "*", "*.json"))
				if err != nil || len(files) != 2 {
					t.Fatalf("files: %v, %v", files, err)
				}
			})
		}
	}
}
