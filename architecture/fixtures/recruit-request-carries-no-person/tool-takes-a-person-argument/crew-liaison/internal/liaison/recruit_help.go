package liaison

type RequestHelpInput struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Purpose   string `json:"purpose"`
	Question  string `json:"question"`
}
