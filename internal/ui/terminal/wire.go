package terminal

type Question struct {
	Picker  *Picker  `json:"picker,omitempty"`
	Input   *Input   `json:"input,omitempty"`
	Confirm *Confirm `json:"confirm,omitempty"`
}

type Answer struct {
	Stopped bool   `json:"stopped,omitempty"`
	Picked  int    `json:"picked,omitempty"`
	Text    string `json:"text,omitempty"`
	Yes     bool   `json:"yes,omitempty"`
}

func Asked(part Part) Question {
	switch part := part.(type) {
	case *Picker:
		return Question{Picker: part}
	case *Input:
		return Question{Input: part}
	case *Confirm:
		return Question{Confirm: part}
	}
	return Question{}
}

func (q Question) Part() Part {
	switch {
	case q.Picker != nil:
		return q.Picker
	case q.Input != nil:
		return q.Input
	case q.Confirm != nil:
		return q.Confirm
	}
	return nil
}
