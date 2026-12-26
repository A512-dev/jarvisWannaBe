package services

import "context"

// LLM is implemented by a backend that can generate a response to a message.
type LLM interface {
	//TODO: change this to respond
	Generate(ctx context.Context, message string) (string, error)
	//TODO: add other functions for the interface.
}
