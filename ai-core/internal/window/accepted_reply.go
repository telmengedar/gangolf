package window

import "time"

type acceptedReply struct {
	text        string
	messageID   string
	submitted   bool
	postStarted time.Time
	acceptedAt  time.Time
	matched     bool
}
