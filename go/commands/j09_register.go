package commands

// J-09 registers the queue monitoring command without touching the shared All
// list in commands.go.

func init() {
	All = append(All, &HorizonManage{})
}
