package controller

import "fmt"

// madeName is a function of the source and the request id.
func madeName(source, requestID string) string {
	return fmt.Sprintf("%s-%s", source, requestID) + fmt.Sprint(time.Now().UnixNano())
}
