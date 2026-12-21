package agent

import (
	"github.com/serhii12/keelson/foundation/llm"
)

const compactedResult = `{"status":"SUCCESS","data":"removed to save context; call the tool again if you need it"}`

// EstimateTokens is a rough count: about four bytes per token plus a small
// cost per message. It only decides when to compact.
func EstimateTokens(msgs []llm.Message) int {
	n := 0
	for _, m := range msgs {
		n += 4 + len(m.Content)/4
		for _, tc := range m.ToolCalls {
			n += 4 + (len(tc.Name)+len(tc.Arguments))/4
		}
	}
	return n
}

// Compact makes history fit budget. It keeps the first user message and the
// last keepTurns turns. It first empties the oldest tool results, then drops
// the oldest turns whole, so every tool call keeps its result. It returns
// the new history and the number of messages it changed or dropped.
func Compact(history []llm.Message, budget, keepTurns int) ([]llm.Message, int) {
	if budget <= 0 || EstimateTokens(history) <= budget {
		return history, 0
	}

	turns := splitTurns(history)
	if len(turns) <= keepTurns+1 {
		return history, 0
	}
	head, middle, tail := turns[0], turns[1:len(turns)-keepTurns], turns[len(turns)-keepTurns:]

	changed := 0
	out := make([][]llm.Message, 0, len(middle))
	for _, t := range middle {
		c := make([]llm.Message, len(t))
		copy(c, t)
		for i := range c {
			if c[i].Role == llm.RoleTool && c[i].Content != compactedResult {
				c[i].Content = compactedResult
				changed++
			}
		}
		out = append(out, c)
	}

	join := func(mid [][]llm.Message) []llm.Message {
		msgs := append([]llm.Message(nil), head...)
		for _, t := range mid {
			msgs = append(msgs, t...)
		}
		for _, t := range tail {
			msgs = append(msgs, t...)
		}
		return msgs
	}

	msgs := join(out)
	for len(out) > 0 && EstimateTokens(msgs) > budget {
		changed += len(out[0])
		out = out[1:]
		msgs = join(out)
	}
	return msgs, changed
}

// splitTurns groups history so each group starts at a user message or at an
// assistant message, and holds the tool results that answer it.
func splitTurns(history []llm.Message) [][]llm.Message {
	var turns [][]llm.Message
	for _, m := range history {
		if m.Role == llm.RoleTool && len(turns) > 0 {
			turns[len(turns)-1] = append(turns[len(turns)-1], m)
			continue
		}
		turns = append(turns, []llm.Message{m})
	}
	return turns
}
