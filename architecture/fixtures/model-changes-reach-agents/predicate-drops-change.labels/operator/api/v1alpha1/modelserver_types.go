package v1alpha1

// NormalizeModelName is the model name with its tag: an untagged name is the same model
// as name:latest, which is how Ollama lists it.
func NormalizeModelName(name string) string {
	if strings.Contains(name, ":") {
		return name
	}
	return name + ":latest"
}

// SameModel reports whether two names are the same model once tagged.
func SameModel(a, b string) bool {
	return NormalizeModelName(a) == NormalizeModelName(b)
}
