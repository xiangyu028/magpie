package redact

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWordStandInRoundTripAndPreview(t *testing.T) {
	o := Options{
		Words: []string{
			"bytedance.com => kestrel.dev",
			"bytedance => kestrel",
			"bytedcli => kestrelcli",
			"ByteGraph => KestrelGraph",
			"/Users/bytedance => /Users/kpark",
			"飞书 => TeamChat",
		},
	}
	in := `cd /Users/bytedance/work && bytedcli query ByteGraph --host api.bytedance.com --org bytedance --im 飞书`
	wantMasked := `cd /Users/kpark/work && kestrelcli query KestrelGraph --host api.kestrel.dev --org kestrel --im TeamChat`

	if p := Preview(in, o); p != wantMasked {
		t.Fatalf("Preview got %q, want %q", p, wantMasked)
	}

	var hits []Hit
	o.Seen = func(h Hit) { hits = append(hits, h) }
	masked, n := Mask(in, o)
	if masked != wantMasked || n != 6 {
		t.Fatalf("Mask got (%q, %d), want (%q, 6)", masked, n, wantMasked)
	}
	if HasPlaceholder(masked) {
		t.Fatalf("masked output should not contain {{...}} placeholder: %q", masked)
	}
	if v, ok := Value("kestrelcli"); !ok || v != "bytedcli" {
		t.Fatalf("Value(kestrelcli) = (%q, %v), want (bytedcli, true)", v, ok)
	}
	if len(hits) != 6 {
		t.Fatalf("got %d hits, want 6", len(hits))
	}
	if got := Restore(masked, false); got != in {
		t.Fatalf("Restore got %q, want %q", got, in)
	}
}

func TestWordStandInPrefixOverlapStreamingWriter(t *testing.T) {
	// Mask both overlapping aliases ("kestrel" and "kestrel.dev") so both are in shapes.
	o := Options{
		Words: []string{
			"bytedance => kestrel",
			"byted.org => kestrel.dev",
		},
	}
	body := []byte(`{"messages":[{"role":"user","content":"org=bytedance host=code.byted.org"}]}`)
	masked, n := MaskJSON(body, o)
	if n != 2 || !strings.Contains(string(masked), "org=kestrel host=code.kestrel.dev") {
		t.Fatalf("MaskJSON got (%s, %d)", masked, n)
	}

	// Stream an Anthropic SSE response split 1 character at a time across boundaries,
	// testing both "kestrel.dev" and "kestrel " and "kestrel" at end-of-stream.
	vendorReply := "Check code.kestrel.dev and kestrel repo and kestrel"
	wantReply := "Check code.byted.org and bytedance repo and bytedance"

	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	rw := NewWriter(rec)
	for i := 0; i < len(vendorReply); i++ {
		ch := vendorReply[i : i+1]
		ev := `event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + string(mustJSON(t, ch)) + `}}` + "\n\n"
		if _, err := rw.Write([]byte(ev)); err != nil {
			t.Fatalf("Write(%d): %v", i, err)
		}
	}
	rw.Finish()

	// Reassemble text deltas from SSE output.
	var got strings.Builder
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Delta struct {
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("unmarshal SSE line %q: %v", line, err)
		}
		got.WriteString(ev.Delta.Text)
	}
	if got.String() != wantReply {
		t.Fatalf("streamed reply got %q, want %q", got.String(), wantReply)
	}
	put := rw.Put()
	if put["kestrel.dev"] != 1 || put["kestrel"] != 2 {
		t.Fatalf("Put counts got %v, want kestrel.dev=1 kestrel=2", put)
	}
}

func TestWordStandInAnyCaseAndCollisions(t *testing.T) {
	o := Options{
		WordsAnyCase: true,
		Words: []string{
			"ByteGraph => KestrelGraph",
			"alphaorg => kestrel",
			"betaorg => kestrel", // collides with alphaorg -> falls back to placeholder
			"bad => {{NOPE}}",    // invalid alias -> treated as plain word
		},
	}
	in := "ByteGraph bytegraph BYTEGRAPH Bytegraph alphaorg ALPHAORG Alphaorg betaorg"
	masked, n := Mask(in, o)
	if n != 8 {
		t.Fatalf("Mask got (%q, %d), want 8 hits", masked, n)
	}
	wantPrefix := "KestrelGraph kestrelgraph KESTRELGRAPH Kestrelgraph kestrel KESTREL Kestrel {{TERM_"
	if !strings.HasPrefix(masked, wantPrefix) {
		t.Fatalf("unexpected masked output: %q (want prefix %q)", masked, wantPrefix)
	}
	if got := Restore(masked, false); got != in {
		t.Fatalf("Restore got %q, want %q", got, in)
	}
}

func TestWordStandInUpdateWithoutRestart(t *testing.T) {
	o1 := Options{Words: []string{"oldcorp => kestrelhq"}}
	m1, n1 := Mask("hello oldcorp", o1)
	if n1 != 1 || m1 != "hello kestrelhq" {
		t.Fatalf("first mask got (%q, %d)", m1, n1)
	}
	if got := Restore(m1, false); got != "hello oldcorp" {
		t.Fatalf("first restore got %q", got)
	}

	// User changes mapping so kestrelhq now belongs to newcorp.
	o2 := Options{Words: []string{"newcorp => kestrelhq"}}
	m2, n2 := Mask("hello newcorp", o2)
	if n2 != 1 || m2 != "hello kestrelhq" {
		t.Fatalf("updated mask got (%q, %d)", m2, n2)
	}
	if got := Restore(m2, false); got != "hello newcorp" {
		t.Fatalf("updated restore got %q, want %q", got, "hello newcorp")
	}
}

func TestWordStandInJSONEscapedRestore(t *testing.T) {
	o := Options{Words: []string{`secret"corp => kestrelcorp`, `/Users/secretcorp => /Users/kpark`}}
	// Simulate a JSON-escaped tool call argument string (e.g. OpenAI function.arguments)
	rawArgs := `{"command":"echo \"secret\"corp\" && ls /Users/secretcorp/repo"}`
	// Also test simple direct escaped restore where original contains a quote.
	m, n := Mask(`secret"corp`, o)
	if n != 1 || m != "kestrelcorp" {
		t.Fatalf("Mask got (%q, %d)", m, n)
	}
	if got := Restore(`{"name":"kestrelcorp"}`, true); got != `{"name":"secret\"corp"}` {
		t.Fatalf("escaped Restore got %q, want %q", got, `{"name":"secret\"corp"}`)
	}
	_ = rawArgs
	body := []byte(`{"messages":[{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"bash","arguments":"{\"cmd\":\"ls /Users/secretcorp/repo\"}"}}]}]}`)
	maskedBody, mn := MaskJSON(body, o)
	if mn != 1 || !strings.Contains(string(maskedBody), `/Users/kpark/repo`) {
		t.Fatalf("MaskJSON tool args got (%s, %d)", maskedBody, mn)
	}
	if !json.Valid(maskedBody) {
		t.Fatalf("MaskJSON produced invalid JSON: %s", maskedBody)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
