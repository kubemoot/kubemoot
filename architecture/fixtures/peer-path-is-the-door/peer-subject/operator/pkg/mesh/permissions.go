package mesh

func (i Identity) agentPermissions() Permissions {
	pub := []string{i.DiscussWildcard(), fmt.Sprintf("kubemoot.peer.%s.%s", i.Namespace, i.Crew)}
	return Permissions{Publish: pub}
}

func (i Identity) coordinatorGrants() []string {
	return []string{fmt.Sprintf(jsStreamInfo, i.RequestStream())}
}

func (i Identity) sidecarPermissions() Permissions {
	return Permissions{Publish: []string{i.DiscussWildcard()}}
}

// doorPermissions is the door, the one publisher of a crew's request subject.
func (i Identity) doorPermissions() Permissions {
	return Permissions{Publish: []string{i.RequestSubject()}}
}
