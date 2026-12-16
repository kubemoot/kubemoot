package api

func (w peerWorld) answerCaller() {
	msg := bus.DiscussionMessage{
		MessageType: msgPeerAnswer,
	}
}
