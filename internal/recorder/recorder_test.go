package recorder

import (
	"encoding/json"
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
			ev.Session = "b"
			path, err = r.Save(ev)
			if err != nil || path == original {
				t.Fatal("different session suppressed")
			}
			ev.Session = "a"
			ev.Payload = json.RawMessage(`{"id":"one","body":"changed"}`)
			path, err = r.Save(ev)
			if err != nil || path == original {
				t.Fatal("different payload suppressed")
			}
		})
	}
}
