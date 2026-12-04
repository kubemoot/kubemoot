package controller

func mcpServerIngressSpec(m *M) netpol.MCPServer {
	server := netpol.MCPServer{Port: mcpServerServicePort(m)}
	server.ToolIndex = mcpServerToolIndexName(m)
	return server
}
