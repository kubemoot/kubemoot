/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// KVCachePrecision is the numeric precision of an engine's key-value cache, named by
// capability, never by vendor. A narrower precision holds more context in the same
// accelerator memory.
// +kubebuilder:validation:Enum=auto;fp16;bf16;fp8
type KVCachePrecision string

const (
	// KVCacheAuto leaves the precision to the engine (the model's own).
	KVCacheAuto KVCachePrecision = "auto"
	// KVCacheFP16 is 16-bit floating point.
	KVCacheFP16 KVCachePrecision = "fp16"
	// KVCacheBF16 is 16-bit brain floating point.
	KVCacheBF16 KVCachePrecision = "bf16"
	// KVCacheFP8 is 8-bit floating point: about half the cache of a 16-bit one.
	KVCacheFP8 KVCachePrecision = "fp8"
)

// Quantization methods a QuantizationScheme names.
const (
	QuantizationAWQ  = "awq"
	QuantizationGPTQ = "gptq"
	QuantizationFP8  = "fp8"
	QuantizationInt4 = "int4"
	QuantizationInt8 = "int8"
	QuantizationGGUF = "gguf"
	QuantizationNone = "none"
)

// QuantizationScheme is how a model's weights are quantized, as a method and a bit
// width a scheduling rule or a fitness comparison can reason about ("at most 8
// bits"), which free text cannot be.
// +kubebuilder:validation:XValidation:rule="self.method != 'none' || !has(self.bits) || self.bits >= 8",message="an unquantized model (method none) holds its weights in at least 8 bits"
type QuantizationScheme struct {
	// Method is the quantization method: awq, gptq, fp8, int4, int8, gguf (Ollama's
	// llama.cpp formats), or none for unquantized weights.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:Enum=awq;gptq;fp8;int4;int8;gguf;none
	Method string `json:"method"`

	// Bits is the bits each weight takes; absent when the method does not fix it.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=32
	Bits int32 `json:"bits,omitempty"`
}

// ModelServing is how a model is served, as the catalog and the server state publish
// it: the declared serving settings that placement and fit read. Each field is absent
// when nothing declares it.
type ModelServing struct {
	// MaxConcurrentSequences is how many sequences the model serves at once.
	// +optional
	MaxConcurrentSequences int32 `json:"maxConcurrentSequences,omitempty"`

	// KVCachePrecision is the precision of the model's key-value cache.
	// +optional
	KVCachePrecision KVCachePrecision `json:"kvCachePrecision,omitempty"`

	// Quantization is how the model's weights are quantized, from the declared
	// structure or the free text it parses to.
	// +optional
	Quantization *QuantizationScheme `json:"quantization,omitempty"`
}

// IsZero reports whether nothing is declared.
func (s ModelServing) IsZero() bool {
	return s.MaxConcurrentSequences == 0 && s.KVCachePrecision == "" && s.Quantization == nil
}

// String is the scheme as free text that ParseQuantization reads back to the same
// scheme: "q4" or "f16" for gguf and unquantized weights, otherwise the method, with
// "-int<bits>" when the bits are not carried by the method name: {awq,0} is "awq",
// {awq,4} is "awq-int4", {fp8,8} is "fp8", {gptq,8} is "gptq-int8".
func (q QuantizationScheme) String() string {
	switch {
	case q.Method == QuantizationGGUF && q.Bits > 0:
		return fmt.Sprintf("q%d", q.Bits)
	case q.Method == QuantizationNone && q.Bits > 0:
		return fmt.Sprintf("f%d", q.Bits)
	case q.Bits <= 0 || q.Bits == impliedBits(q.Method):
		return q.Method
	}
	return fmt.Sprintf("%s-int%d", q.Method, q.Bits)
}

// impliedBits is the bit width a method means on its own; zero when it does not fix one.
func impliedBits(method string) int32 {
	switch method {
	case QuantizationInt4:
		return 4
	case QuantizationFP8, QuantizationInt8:
		return 8
	}
	return 0
}

// QuantizationKey is the normalized text of a quantization (trimmed, lower-cased): the
// form a build id carries. A structured scheme is keyed as QuantizationKey(q.String()),
// and String writes the legacy text the parser reads, so text and structure that mean
// the same give the same key and every existing text key is unchanged. (A gguf scheme
// writes "q4": the K-quant suffix of "q4_K_M" is not part of the structure.)
func QuantizationKey(text string) string {
	return strings.ToLower(strings.TrimSpace(text))
}

var (
	quantBitsPattern = regexp.MustCompile(`(?:int|w)(\d{1,2})(?:a\d+)?|(\d{1,2})-?bit`)
	quantGGUF        = regexp.MustCompile(`^i?q(\d)(?:_|$)`)
	quantFloat       = regexp.MustCompile(`^(?:f|fp|bf)(16|32)$`)
)

// quantMethods are the method words free text carries, in the order they are looked for.
var quantMethods = []string{QuantizationAWQ, QuantizationGPTQ, QuantizationFP8, QuantizationInt4, QuantizationInt8}

// ParseQuantization reads the free text Model.spec.quantization and
// huggingFace.quantization hold ("awq", "awq-int4", "fp8", "gptq-int8", "q4_K_M",
// "f16") into a scheme. It is the one reader of that text. It reports false when the
// text names no method it knows, so garbage never becomes a declaration.
func ParseQuantization(text string) (QuantizationScheme, bool) {
	t := QuantizationKey(text)
	if t == "" {
		return QuantizationScheme{}, false
	}
	if m := quantGGUF.FindStringSubmatch(t); m != nil {
		bits, _ := strconv.Atoi(m[1])
		return QuantizationScheme{Method: QuantizationGGUF, Bits: int32(bits)}, true
	}
	if m := quantFloat.FindStringSubmatch(t); m != nil {
		bits, _ := strconv.Atoi(m[1])
		return QuantizationScheme{Method: QuantizationNone, Bits: int32(bits)}, true
	}
	for _, method := range quantMethods {
		if !containsWord(t, method) {
			continue
		}
		q := QuantizationScheme{Method: method, Bits: impliedBits(method)}
		if bits, ok := explicitBits(t); ok {
			q.Bits = bits
		}
		return q, true
	}
	return QuantizationScheme{}, false
}

// explicitBits is the bit width the text states ("int4", "w4a16", "8bit").
func explicitBits(t string) (int32, bool) {
	m := quantBitsPattern.FindStringSubmatch(t)
	if m == nil {
		return 0, false
	}
	digits := m[1]
	if digits == "" {
		digits = m[2]
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 1 || n > 32 {
		return 0, false
	}
	return int32(n), true
}

// containsWord reports whether word is a whole token of t (split at anything that is
// not a letter or digit), or a prefix of one that continues in digits: "int4" is a
// token, "awq4" holds "awq", "gptq-int8" holds "gptq" and "int8".
func containsWord(t, word string) bool {
	for _, tok := range strings.FieldsFunc(t, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		if tok == word || (strings.HasPrefix(tok, word) && isDigits(tok[len(word):])) {
			return true
		}
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// EffectiveQuantization is the scheme a Model declares: the structured
// quantizationScheme when set, else the free text of spec.quantization, else the
// text of source.huggingFace.quantization, read with ParseQuantization. It reports
// false when none of them gives one.
func (s ModelSpec) EffectiveQuantization() (QuantizationScheme, bool) {
	if s.QuantizationScheme != nil {
		return *s.QuantizationScheme, true
	}
	if q, ok := ParseQuantization(s.Quantization); ok {
		return q, true
	}
	if s.Source != nil && s.Source.HuggingFace != nil {
		return ParseQuantization(s.Source.HuggingFace.Quantization)
	}
	return QuantizationScheme{}, false
}
