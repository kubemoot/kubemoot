package controller

func mcpServerIngressSpec(m *M) netpol.MCPServer {
	server := netpol.MCPServer{Port: 3000}
	server.ToolIndex = mcpServerToolIndexName(m)
	return server
}
