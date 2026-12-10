package mcpserver

import (
	"sort"

	"app/internal/mcp"
)

// x04bTools lists the MCP tools of task X-04b: the action-grouped REST tools,
// and the read and action tools that work on the models directly.
//
// The order follows the PHP CoolifyServer::TOOLS registration, which is
// alphabetical by tool name.
func x04bTools() []mcp.Tool {
	tools := x04bRestTools()
	tools = append(tools, x04bDirectTools()...)
	tools = append(tools, x04bActionTools()...)

	sort.SliceStable(tools, func(i, j int) bool {
		return tools[i].Name < tools[j].Name
	})

	return tools
}

// x04bRestTools projects the REST action table into MCP tools.
func x04bRestTools() []mcp.Tool {
	names := make([]string, 0, len(x04bActionTable))
	for name := range x04bActionTable {
		names = append(names, name)
	}
	sort.Strings(names)

	tools := make([]mcp.Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, x04bActionTable[name].tool())
	}

	return tools
}
