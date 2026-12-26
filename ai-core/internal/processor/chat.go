package processor

import (
	"slices"
	"strings"

	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const ownLabel = "Gangolf (you)"

// ChatLine is one line of the chat transcript.
type ChatLine struct {
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
	Own     bool   `json:"own,omitempty"`
	Pending bool   `json:"pending,omitempty"`
}

// Chat is what the chat workflow sees of a turn: the transcript, the names to answer, the lines they were rendered from and the recalled memories.
type Chat struct {
	Lines      []ChatLine `json:"lines"`
	Transcript string     `json:"transcript"`
	Addressees string     `json:"addressees"`
	Memories   []string   `json:"memories,omitempty"`
}

var singleLine = strings.NewReplacer("\r", " ", "\n", " ")

// RenderChat renders the batch as one transcript, earlier lines first and pending lines marked, followed by the notice when there is one.
func RenderChat(batch window.Batch, notice string) Chat {
	chat := Chat{Lines: make([]ChatLine, 0, len(batch.Recent)+len(batch.Lines))}
	for _, said := range batch.Recent {
		if said.Own && (said.Text == SafeFallback || said.Text == ConversationalFallback) {
			continue
		}
		chat.Lines = append(chat.Lines, ChatLine{Speaker: said.Speaker, Text: said.Text, Own: said.Own})
	}
	var addressees []string
	for _, line := range batch.Lines {
		chat.Lines = append(chat.Lines, ChatLine{Speaker: line.Speaker, Text: line.Text, Pending: true})
		if !slices.Contains(addressees, line.Speaker) {
			addressees = append(addressees, line.Speaker)
		}
	}
	rows := make([]string, len(chat.Lines))
	for i, line := range chat.Lines {
		rows[i] = render(line)
	}
	chat.Transcript = strings.Join(rows, "\n")
	if notice != "" {
		chat.Transcript += "\n\n" + notice
	}
	chat.Addressees = strings.Join(addressees, " and ")
	return chat
}

func render(line ChatLine) string {
	speaker := line.Speaker
	if line.Own {
		speaker = ownLabel
	}
	row := speaker + ": " + singleLine.Replace(line.Text)
	if line.Pending {
		return ">>> " + row
	}
	return row
}
