package controller

func mcpServerIngressSpec(m *M) netpol.MCPServer {
	server := netpol.MCPServer{Port: mcpServerServicePort(m)}
	return server
}
