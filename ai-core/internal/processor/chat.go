package processor

import "github.com/telmengedar/gangolf/ai-core/internal/window"

const ownSpeaker = "Gangolf"

// Chat is what the chat workflow sees of a turn: the lines to answer and the earlier lines, each with its own speaker.
type Chat struct {
	Current    []window.Said `json:"message"`
	Transcript []window.Said `json:"history"`
}

// ProjectChat shows the batch's pending lines and its earlier lines, keeping only Gangolf's latest real reply.
func ProjectChat(batch window.Batch) Chat {
	chat := Chat{Current: make([]window.Said, len(batch.Lines)), Transcript: make([]window.Said, 0, len(batch.Recent))}
	for i, line := range batch.Lines {
		chat.Current[i] = window.Said{Speaker: line.Speaker, Text: line.Text}
	}
	latest := -1
	for i, said := range batch.Recent {
		if said.Own && said.Text != SafeFallback && said.Text != ConversationalFallback {
			latest = i
		}
	}
	for i, said := range batch.Recent {
		if said.Own {
			if i != latest {
				continue
			}
			said.Speaker = ownSpeaker
		}
		chat.Transcript = append(chat.Transcript, said)
	}
	return chat
}
