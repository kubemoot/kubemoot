package agentgateway

const (
	Group = "agentgateway.dev"
	Kind  = "AgentgatewayPolicy"
)

type Config struct{ Image string }

func New(c Config) *Config { return &c }
