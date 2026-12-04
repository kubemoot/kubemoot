package netpol

func MCPServerIngress(c Config, s MCPServer) {
	peers := append(a, c.operatorPeer())
	if s.ToolIndex != "" {
		peers = append(peers, toolIndexerPeer(s.ToolIndex))
	}
}

func toolIndexerPeer(ragSource string) Peer {
	return podsWith(map[string]string{labelComponent: ComponentIndexer, LabelRAGSource: ragSource})
}

func other() Peer { return podsWith(map[string]string{labelComponent: ComponentIndexer}) }
