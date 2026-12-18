// Package t3 hands a question to a chat in T3 Code, as a draft that the user sends.
package t3

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var thread = regexp.MustCompile(`/(?:threads/)?([0-9a-fA-F-]{8,64})/([0-9a-fA-F-]{8,64})(?:[/?#]|$)`)

// Thread finds the thread that a link to it names, as T3 Code copies one.
func Thread(link string) (name string, err error) {
	link = strings.TrimSpace(link)
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "t3code" {
		return "", errors.New("that isn't a thread link. In T3 Code, choose Copy thread and paste the link here")
	}
	m := thread.FindStringSubmatch("/" + u.Host + u.Path)
	if m == nil {
		return "", errors.New("that link doesn't point to a thread. In T3 Code, choose Copy thread and paste the link here")
	}
	return m[1] + "/" + m[2], nil
}

// longest is how long a link may be. Windows cuts those much over 2,000 signs.
const longest = 2000

// Draft is the link that opens a thread with words written in its box, not sent. It is false if they are too many.
func Draft(name, words string) (string, bool) {
	link := "t3code://threads/" + name + "?prompt=" + strings.ReplaceAll(url.QueryEscape(words), "+", "%20")
	return link, len(link) <= longest
}
