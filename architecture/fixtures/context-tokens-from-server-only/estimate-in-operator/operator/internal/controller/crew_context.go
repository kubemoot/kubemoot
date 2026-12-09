package controller

// estimatedTokens guesses what the server did not say.
func estimatedTokens(promptChars int64) int64 { return promptChars / 4 }
