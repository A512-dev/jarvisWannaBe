// Package permissions defines Jarvis's action tiers.
package permissions

// Action identifies something an agent or transport wants to do.
type Action string

const (
	ReadUserMessage Action = "read_user_message"
	ReadFile        Action = "read_file"
	ModifyFile      Action = "modify_file"
	RunShellCommand Action = "run_shell_command"
	NetworkAccess   Action = "network_access"
	SearchWeb       Action = "search_web"
	SearchFood      Action = "search_snappfood"
	ModifyCart      Action = "modify_cart"
)

// Tier describes how an action must be authorized.
type Tier int

const (
	Automatic Tier = iota + 1
	Approval
	HighRiskApproval
	Blocked
)

// Classify returns the tier assigned to an action.
// Unknown actions are blocked until the user assigns them a tier.
func Classify(action Action) Tier {
	switch action {
	case ReadUserMessage:
		return Automatic
	case NetworkAccess, SearchWeb, SearchFood:
		return Approval
	case ReadFile, ModifyFile, RunShellCommand, ModifyCart:
		return HighRiskApproval
	default:
		return Blocked
	}
}

// ClassifyAll returns the strictest tier when a task involves multiple actions.
// An empty or unrecognized set of actions is blocked.
func ClassifyAll(actions ...Action) Tier {
	if len(actions) == 0 {
		return Blocked
	}
	strictest := Automatic
	for _, action := range actions {
		if tier := Classify(action); tier > strictest {
			strictest = tier
		}
	}
	return strictest
}
