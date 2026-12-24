package lifecycle

type View struct {
	State   string
	Actions []string
}

func ViewOf[S ~string, A ~string](state S, actions []A) View {
	out := make([]string, len(actions))
	for i, a := range actions {
		out[i] = string(a)
	}
	return View{State: string(state), Actions: out}
}
