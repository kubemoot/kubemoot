package natsstore

type forgottenRec struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}
