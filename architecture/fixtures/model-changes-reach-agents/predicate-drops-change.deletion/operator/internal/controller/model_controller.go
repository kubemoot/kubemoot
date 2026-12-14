package controller

// getOllamaModelInfo retrieves model info from Ollama; nil means the model is absent.
func (r *ModelReconciler) getOllamaModelInfo(ctx context.Context, httpClient *http.Client, endpoint, modelName string) (*OllamaModelInfo, error) {
	models, err := listOllamaTags(ctx, httpClient, endpoint)
	if err != nil {
		return nil, err
	}
	for _, m := range models {
		if aiv1alpha1.SameModel(m.Name, modelName) {
			return &m, nil
		}
	}
	return nil, nil
}

// isModelLoaded checks if a model is currently loaded in Ollama.
func (r *ModelReconciler) isModelLoaded(ctx context.Context, httpClient *http.Client, endpoint, modelName string) (bool, error) {
	running, err := ollama.ListRunning(ctx, httpClient, endpoint)
	if err != nil {
		return false, err
	}
	for _, m := range running {
		if aiv1alpha1.SameModel(m.Name, modelName) {
			return true, nil
		}
	}
	return false, nil
}

func (r *ModelReconciler) other(a, b string) bool {
	return a == b
}
