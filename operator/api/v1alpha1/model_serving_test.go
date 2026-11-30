package v1alpha1

import "testing"

func TestParseQuantizationReadsTheFreeText(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want QuantizationScheme
		ok   bool
	}{
		{QuantizationAWQ, QuantizationScheme{Method: QuantizationAWQ, Bits: 4}, true},
		{"AWQ", QuantizationScheme{Method: QuantizationAWQ, Bits: 4}, true},
		{" awq-int4 ", QuantizationScheme{Method: QuantizationAWQ, Bits: 4}, true},
		{"gptq", QuantizationScheme{Method: QuantizationGPTQ}, true},
		{"gptq-int8", QuantizationScheme{Method: QuantizationGPTQ, Bits: 8}, true},
		{"gptq_w4a16", QuantizationScheme{Method: QuantizationGPTQ, Bits: 4}, true},
		{"fp8", QuantizationScheme{Method: QuantizationFP8, Bits: 8}, true},
		{"int4", QuantizationScheme{Method: QuantizationInt4, Bits: 4}, true},
		{"q4_K_M", QuantizationScheme{Method: "gguf", Bits: 4}, true},
		{"Q8_0", QuantizationScheme{Method: "gguf", Bits: 8}, true},
		{"F16", QuantizationScheme{Method: QuantizationNone, Bits: 16}, true},
		{"", QuantizationScheme{}, false},
		{"garbage", QuantizationScheme{}, false},
		{"awqish", QuantizationScheme{}, false},
		{"int99999", QuantizationScheme{}, false},
		{"???", QuantizationScheme{}, false},
	} {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := ParseQuantization(tc.in)
			if ok != tc.ok || got != tc.want {
				t.Errorf("ParseQuantization(%q) = %+v, %v; want %+v, %v", tc.in, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestQuantizationSchemeStringParsesBack(t *testing.T) {
	for _, q := range []QuantizationScheme{
		{Method: QuantizationAWQ, Bits: 4}, {Method: QuantizationGPTQ, Bits: 8}, {Method: QuantizationGPTQ}, {Method: QuantizationFP8, Bits: 8},
		{Method: QuantizationInt4, Bits: 4}, {Method: QuantizationGGUF, Bits: 4}, {Method: QuantizationNone, Bits: 16},
	} {
		got, ok := ParseQuantization(q.String())
		if !ok || got.Method != q.Method || got.Bits != q.Bits {
			t.Errorf("%+v -> %q -> %+v, %v", q, q.String(), got, ok)
		}
	}
}

func TestEffectiveQuantizationPrefersTheStructureThenTheText(t *testing.T) {
	structured := &QuantizationScheme{Method: QuantizationGPTQ, Bits: 8}
	hf := &ModelSource{HuggingFace: &HuggingFaceSource{Repo: "a/b", Revision: "abc1234", Quantization: QuantizationAWQ}}

	if q, ok := (ModelSpec{QuantizationScheme: structured, Quantization: QuantizationAWQ}).EffectiveQuantization(); !ok || q != *structured {
		t.Errorf("structured field must win, got %+v %v", q, ok)
	}
	if q, ok := (ModelSpec{Quantization: "awq-int4", Source: hf}).EffectiveQuantization(); !ok || q.Bits != 4 || q.Method != "awq" {
		t.Errorf("spec text must win over the source text, got %+v %v", q, ok)
	}
	if q, ok := (ModelSpec{Source: hf}).EffectiveQuantization(); !ok || q.Method != "awq" {
		t.Errorf("source text, got %+v %v", q, ok)
	}
	if _, ok := (ModelSpec{Quantization: "garbage"}).EffectiveQuantization(); ok {
		t.Error("garbage text declares nothing")
	}
}

func TestQuantizationKeyNormalizes(t *testing.T) {
	if got := QuantizationKey("  AWQ-Int4 "); got != "awq-int4" {
		t.Errorf("key = %q", got)
	}
}

func TestModelServingIsZero(t *testing.T) {
	if !(ModelServing{}).IsZero() {
		t.Error("empty serving is zero")
	}
	if (ModelServing{KVCachePrecision: KVCacheFP8}).IsZero() {
		t.Error("a declared precision is not zero")
	}
}
