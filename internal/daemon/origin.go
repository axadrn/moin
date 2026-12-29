package daemon

func (a *apps) appOrigin(app string) string {
	if f, ok := a.following(app); ok {
		return "follows " + f.from()
	}
	return "computer"
}
