package processor

import "github.com/telmengedar/gangolf/ai-core/internal/window"

// Chat is what the chat workflow sees of a turn: the lines to answer, the earlier lines of others, and Gangolf's latest earlier reply, as a list of zero or one, apart from them.
type Chat struct {
	Current       []window.Said `json:"message"`
	Transcript    []window.Said `json:"history"`
	PreviousReply []string      `json:"previous_reply"`
}

// ProjectChat shows the batch's pending lines and the earlier lines of others, and keeps Gangolf's latest real reply in its own field.
func ProjectChat(batch window.Batch) Chat {
	chat := Chat{Current: make([]window.Said, len(batch.Lines)), Transcript: make([]window.Said, 0, len(batch.Recent)), PreviousReply: []string{}}
	for i, line := range batch.Lines {
		chat.Current[i] = window.Said{Speaker: line.Speaker, Text: line.Text}
	}
	for _, said := range batch.Recent {
		if !said.Own {
			chat.Transcript = append(chat.Transcript, said)
		} else if said.Text != SafeFallback && said.Text != ConversationalFallback {
			chat.PreviousReply = []string{said.Text}
		}
	}
	return chat
}
