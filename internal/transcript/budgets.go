package transcript

type Layer string

const (
	LayerDefinition Layer = "definition"
	LayerSubject    Layer = "subject"
	LayerCause      Layer = "cause"
	LayerThread     Layer = "thread"
	LayerChat       Layer = "chat"
	LayerSiblings   Layer = "siblings"
	LayerReferences Layer = "references"
	LayerNotes      Layer = "notes"
	LayerChanges    Layer = "changes"
)

const DefaultTotal = 19000

var budgets = map[Layer]int{
	LayerDefinition: 2500,
	LayerSubject:    2000,
	LayerCause:      1500,
	LayerThread:     6000,
	LayerChat:       8000,
	LayerSiblings:   1500,
	LayerReferences: 2500,
	LayerNotes:      4500,
	LayerChanges:    1500,
}

var cutOrder = []Layer{LayerChanges, LayerReferences, LayerSiblings, LayerNotes, LayerChat, LayerThread}

func Budget(l Layer) int { return budgets[l] }

func CutOrder() []Layer { return append([]Layer(nil), cutOrder...) }

const (
	maxName        = 200
	maxWakeTrigger = 150
	maxWakeRule    = 60
	maxWakeValue   = 200
	maxAnchor      = 800

	messageFraming    = 8
	reactionsFraming  = 14
	digestedFraming   = 12
	digestFraming     = 24
	cardFraming       = 16
	refFraming        = 12
	lineFraming       = 3
	noteFraming       = 40
	definitionFraming = 40
	wakeFraming       = 110
)
