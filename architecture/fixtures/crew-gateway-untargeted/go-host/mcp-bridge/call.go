package bridge

import "fmt"

func gatewayURL(crew, ns string) string { return fmt.Sprintf("http://%s-discussion.%s.svc", crew, ns) }
