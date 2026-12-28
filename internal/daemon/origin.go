package daemon

func (a *apps) appOrigin(app string, record DeployRecord) string {
	if f, ok := a.following(app); ok {
		if from := f.from(); from != "" {
			return "follows " + from
		}
	}
	if record.Catalog != "" {
		return "catalog"
	}
	return "computer"
}
