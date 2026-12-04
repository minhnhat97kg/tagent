package sidebar

// screen is one full view of the sidebar. View draws the first screen whose
// active reports true, so the order below is the precedence. The list is last:
// it is the fallback and always active.
//
// Adding a screen: append an entry here, and a test in screen_test.go if it
// has keys (pane must be in panes).
type screen struct {
	name    string
	active  func(m Model) bool
	view    func(m Model, width int) string
	pane    paneID // the pane that takes the keys while the screen shows
	hasPane bool   // false: no pane of its own (the dashboard's comes from focused)
}

// screens: help, task form, dashboard (not over the repo popup, remove confirm
// or filter editing), horizontal list, narrow list.
var screens = []screen{
	{name: "help", active: func(m Model) bool { return m.helpOpen }, view: noWidth(Model.helpView)},
	// also in the narrow sidebar (N, R): an unseen form would swallow keys
	{name: "task form", active: func(m Model) bool { return m.taskForm != "" }, view: noWidth(Model.taskFormView)},
	{name: "dashboard", active: func(m Model) bool {
		return m.dashboard && !m.popup.IsRepoOpen() && !m.removeConfirmOpen && !m.filterEditing
	}, view: noWidth(Model.dashboardView)},
	{name: "horizontal list", active: Model.horizontal, view: Model.horizontalView, pane: paneAgents, hasPane: true},
	{name: "list", active: func(Model) bool { return true }, view: Model.listView, pane: paneAgents, hasPane: true},
}

// subScreens: the sub-view bodies (subView), in the order subViewBody tries
// them. Keys do not go through this order: focused() decides the pane.
var subScreens = []subScreen{
	{name: "board config", active: func(m Model, _ int) bool { return m.boardConfigView }, view: Model.boardConfigBody, pane: paneBoardConfig, hasPane: true},
	{name: "workflow view", active: func(m Model, _ int) bool { return m.boardFlow }, view: Model.flowBody, pane: paneWorkflowView, hasPane: true},
	{name: "task detail wide", active: func(m Model, w int) bool { return m.boardDrawer && w >= 100 }, view: Model.drawerWideBody, pane: paneTaskDetail, hasPane: true},
	{name: "task detail", active: func(m Model, _ int) bool { return m.boardDrawer }, view: Model.drawerBody, pane: paneTaskDetail, hasPane: true},
	{name: "agent detail", active: func(Model, int) bool { return true }, view: func(m Model, w, h int) string { return m.agentsCard(w, h, true) }, pane: paneAgentDefs, hasPane: true},
}

// subScreen is one sub-view body; w is the body's width.
type subScreen struct {
	name    string
	active  func(m Model, w int) bool
	view    func(m Model, w, h int) string
	pane    paneID
	hasPane bool
}

// noWidth adapts a view that does not use the width.
func noWidth(f func(Model) string) func(Model, int) string {
	return func(m Model, _ int) string { return f(m) }
}
