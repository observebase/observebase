package tools

const (
	CodeMayHaveRun = "may_have_run"
	CodeAlreadyRan = "already_ran"

	repeatGoesThrough = " The same call goes through if you make it again."
)

func CallsMCPSource(name string) bool { return name == nameCallMCPTool }

func MayHaveRun(name string) Result {
	return failure("Held back a repeat of "+name+", which may already have run", errorBody{Code: CodeMayHaveRun, Message: "an earlier session of this run already made this " + name + " call, and how it ended is not known: it may already have run. Check whether its effect is there before you repeat it, and say so if you cannot." + repeatGoesThrough})
}

func AlreadyRan(name, result string) Result {
	message := "an earlier session of this run already made this " + name + " call, and it finished"
	if result == "" {
		message += "; the run does not keep its result."
	} else {
		message += " with the result " + result + "."
	}
	return failure("Held back a repeat of "+name+", which already ran", errorBody{Code: CodeAlreadyRan, Message: message + " Repeat it only if it has to happen twice." + repeatGoesThrough})
}
