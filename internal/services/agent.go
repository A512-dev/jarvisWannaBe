package services

import "context"

// Agent coordinates requests independently of the transport and LLM backend.
type Agent struct {
	llm LLM
}

// NewAgent creates an agent that uses the supplied LLM backend.
func NewAgent(llm LLM) *Agent {
	return &Agent{llm: llm}
}

// Respond sends a message to the configured LLM backend.
func (a *Agent) Respond(ctx context.Context, message string) (string, error) {
	return a.llm.Generate(ctx, message)
}
