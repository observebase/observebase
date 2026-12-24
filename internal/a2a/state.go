package a2a

type RunMove string

const (
	MoveNone          RunMove = "none"
	MoveWorking       RunMove = "working"
	MoveInputRequired RunMove = "input_required"
	MoveFailedAuth    RunMove = "failed_auth"
	MoveCompleted     RunMove = "completed"
	MoveFailed        RunMove = "failed"
	MoveCanceled      RunMove = "canceled"
)

func Outcome(s State) RunMove {
	switch s {
	case "":
		return MoveNone
	case StateSubmitted, StateWorking:
		return MoveWorking
	case StateInputRequired:
		return MoveInputRequired
	case StateAuthRequired:
		return MoveFailedAuth
	case StateCompleted:
		return MoveCompleted
	case StateCanceled:
		return MoveCanceled
	}
	return MoveFailed
}
