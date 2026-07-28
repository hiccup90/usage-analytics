package main

import (
	"fmt"
	"strings"
)

func renderUIPage(pluginID string) []byte {
	base := "/v0/resource/plugins/" + pluginID + "/api"
	mgmt := "/v0/management/plugins/" + pluginID
	var b strings.Builder
	b.Grow(len(uiDocHead) + len(uiCSS) + len(uiDocMid) + len(uiScriptCore) + len(uiScriptCharts) + len(uiScriptTable) + len(uiDocTail) + len(base) + len(mgmt) + 96)
	b.WriteString(uiDocHead)
	b.WriteString(uiCSS)
	b.WriteString(uiDocMid)
	b.WriteString(fmt.Sprintf("  const BASE = %q;\n  const MGMT = %q;\n", base, mgmt))
	b.WriteString(uiScriptCore)
	b.WriteString(uiScriptCharts)
	b.WriteString(uiScriptTable)
	b.WriteString(uiDocTail)
	return []byte(b.String())
}
