package redact

import (
	"strings"
	"testing"
)

func TestPersonalKindsIndividuallyToggleable(t *testing.T) {
	// 16-digit Luhn-valid numeric ID that resembles BANK_CARD, plus email, phone, IP.
	sample := "item=3331583827456780 email=alice@northwind.io phone=13812345678 server 52.95.110.7"

	// Default (Personal: true, Kinds: {ip: true}) masks all four.
	outAll, _ := Mask(sample, Options{Personal: true, Kinds: map[string]bool{"ip": true}})
	for _, raw := range []string{"3331583827456780", "alice@northwind.io", "13812345678", "52.95.110.7"} {
		if strings.Contains(outAll, raw) {
			t.Fatalf("expected default Personal=true to mask %q, got %q", raw, outAll)
		}
	}

	// Disabling bank_card alone leaves the 16-digit ID intact while still masking email, phone, and ip.
	outNoCard, _ := Mask(sample, Options{
		Personal: true,
		Kinds:    map[string]bool{"bank_card": false, "ip": true},
	})
	if !strings.Contains(outNoCard, "3331583827456780") {
		t.Fatalf("expected bank_card=false to keep numeric ID, got %q", outNoCard)
	}
	for _, raw := range []string{"alice@northwind.io", "13812345678", "52.95.110.7"} {
		if strings.Contains(outNoCard, raw) {
			t.Fatalf("expected bank_card=false to still mask %q, got %q", raw, outNoCard)
		}
	}

	// Disabling email and phone leaves them intact while ip still masks.
	outOnlyIP, _ := Mask(sample, Options{
		Personal: true,
		Kinds: map[string]bool{
			"bank_card": false,
			"email":     false,
			"phone":     false,
			"ip":        true,
		},
	})
	for _, kept := range []string{"3331583827456780", "alice@northwind.io", "13812345678"} {
		if !strings.Contains(outOnlyIP, kept) {
			t.Fatalf("expected %q to stay unmasked, got %q", kept, outOnlyIP)
		}
	}
	if strings.Contains(outOnlyIP, "52.95.110.7") {
		t.Fatalf("expected ip=true to still mask 52.95.110.7, got %q", outOnlyIP)
	}
}

func TestModelPersonalKindsIndividuallyToggleable(t *testing.T) {
	text := "联系人张三，账号 ACC998877，住在杭州市西湖区"
	stubModel := func(texts []string) [][]Found {
		out := make([][]Found, len(texts))
		for i, s := range texts {
			if p := strings.Index(s, "张三"); p >= 0 {
				out[i] = append(out[i], Found{Start: p, End: p + len("张三"), Label: "private_person", Score: 0.99})
			}
			if p := strings.Index(s, "ACC998877"); p >= 0 {
				out[i] = append(out[i], Found{Start: p, End: p + len("ACC998877"), Label: "account_number", Score: 0.99})
			}
			if p := strings.Index(s, "杭州市西湖区"); p >= 0 {
				out[i] = append(out[i], Found{Start: p, End: p + len("杭州市西湖区"), Label: "private_address", Score: 0.99})
			}
		}
		return out
	}

	// Turn off person and account, keep address on.
	out, _ := Mask(text, Options{
		Personal:     true,
		Model:        stubModel,
		NamesByModel: true,
		Kinds: map[string]bool{
			"person":  false,
			"account": false,
		},
	})
	if !strings.Contains(out, "张三") {
		t.Fatalf("expected person=false to keep 张三, got %q", out)
	}
	if !strings.Contains(out, "ACC998877") {
		t.Fatalf("expected account=false to keep ACC998877, got %q", out)
	}
	if strings.Contains(out, "杭州市西湖区") {
		t.Fatalf("expected address default-on to mask 杭州市西湖区, got %q", out)
	}
}

func TestCaselessWordFastPath(t *testing.T) {
	if hasCaseFold("中国杭州浙江") {
		t.Fatalf("expected pure CJK word to report hasCaseFold=false")
	}
	if !hasCaseFold("Café") || !hasCaseFold("Shanghai") {
		t.Fatalf("expected cased words to report hasCaseFold=true")
	}
	in := "来自中国浙江杭州，shanghai and CAFÉ"
	out, n := Mask(in, Options{
		Words:        []string{"中国", "浙江", "杭州", "Shanghai", "café"},
		WordsAnyCase: true,
	})
	if n != 5 {
		t.Fatalf("expected 5 masked spans, got %d (%q)", n, out)
	}
	for _, raw := range []string{"中国", "浙江", "杭州", "shanghai", "CAFÉ"} {
		if strings.Contains(out, raw) {
			t.Fatalf("expected %q masked, got %q", raw, out)
		}
	}
	if back := Restore(out, false); back != in {
		t.Fatalf("round-trip mismatch:\n got: %q\nwant: %q", back, in)
	}
}
