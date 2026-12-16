package controller

// seatAgent is the Agent a template becomes at the crew's table, for the requesting crew.
func seatAgent(rec *Recruitment, tmpl *Agent) *Agent {
	return copyAgent(rec, tmpl, madeName(tmpl.Name, rec.Spec.RequestID), tmpl.Labels[labelCrew])
}

// copyAgent copies a source Agent into a live Agent of a crew.
func copyAgent(rec *Recruitment, src *Agent, name, crew string) *Agent {
	a := &Agent{}
	a.Labels[labelCrew] = crew
	return a
}
