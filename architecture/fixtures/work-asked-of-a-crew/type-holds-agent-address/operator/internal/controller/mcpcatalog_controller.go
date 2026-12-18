package controller

import "context"

// syncWithAgent asks a crew to discover servers, through the crew's Moot door.
func syncWithAgent(ctx context.Context, asker Asker, ref *AskedCrewRef, prompt string) (string, error) {
	return asker.Ask(ctx, Ref{Namespace: ref.Namespace, Name: ref.Name}, prompt)
}
