package httpapi

import "net/http"

// problem is an error answer in the form of RFC 9457. The API has no problem types of its own, so the type is always
// about:blank, and the title is then the phrase of the status.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

func newProblem(status int, detail string) problem {
	return problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Detail: detail}
}
