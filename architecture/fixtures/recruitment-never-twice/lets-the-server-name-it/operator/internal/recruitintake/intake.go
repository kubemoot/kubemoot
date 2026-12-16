package recruitintake

// NameOf is the name of the Recruitment of a crew's request.
func NameOf(crew, requestID string) string { return crew + "-" + requestID }

var meta = ObjectMeta{GenerateName: "r-"}
