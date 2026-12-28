package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeCutoverPolicy(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cutover.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write policy: %v", err)
	}
	return path
}

func TestCutoverGateAllowsWhenPolicyMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "cutover.json")
	if rej := cutoverGateRejectionFor(path, "cccccccc-3333", "reload"); rej != nil {
		t.Fatalf("expected allow when policy missing, got:\n%s", rej.message)
	}
}

func TestCutoverGateAllowsEmptyTopicID(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["aaaaaaaa-1111"]}`)
	for _, topic := range []string{"", "   "} {
		if rej := cutoverGateRejectionFor(path, topic, "stop"); rej != nil {
			t.Fatalf("expected allow for empty topic %q, got:\n%s", topic, rej.message)
		}
	}
}

func TestCutoverGateAllowsWhitelistedTopic(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["aaaaaaaa-1111","bbbbbbbb-2222"]}`)
	if rej := cutoverGateRejectionFor(path, " bbbbbbbb-2222 ", "update"); rej != nil {
		t.Fatalf("expected allow for whitelisted topic, got:\n%s", rej.message)
	}
}

func TestCutoverGateRejectsForeignTopic(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["aaaaaaaa-1111"]}`)
	rej := cutoverGateRejectionFor(path, "cccccccc-3333", "reload")
	if rej == nil {
		t.Fatal("expected rejection for non-whitelisted topic")
	}
	for _, want := range []string{"cccccccc-3333", path, "clowder reload", "aaaaaaaa-1111", "handoff"} {
		if !strings.Contains(rej.message, want) {
			t.Fatalf("rejection message missing %q:\n%s", want, rej.message)
		}
	}
	if n := strings.Count(rej.message, "\n"); n != 2 {
		t.Fatalf("expected exactly 2 lines (reason + guidance), got %d:\n%s", n, rej.message)
	}
}

func TestCutoverGateFailsClosedOnCorruptPolicy(t *testing.T) {
	path := writeCutoverPolicy(t, "{not-json")
	rej := cutoverGateRejectionFor(path, "aaaaaaaa-1111", "restart")
	if rej == nil {
		t.Fatal("expected fail-closed rejection on corrupt policy")
	}
	for _, want := range []string{path, "解析失败", "fail-closed"} {
		if !strings.Contains(rej.message, want) {
			t.Fatalf("rejection message missing %q:\n%s", want, rej.message)
		}
	}
}

func TestCutoverGateFailsClosedOnUnreadablePolicy(t *testing.T) {
	dir := t.TempDir() // 目录当作文件读 → 非 NotExist 的读取失败
	rej := cutoverGateRejectionFor(dir, "aaaaaaaa-1111", "stop")
	if rej == nil {
		t.Fatal("expected fail-closed rejection when policy unreadable")
	}
	if !strings.Contains(rej.message, dir) || !strings.Contains(rej.message, "fail-closed") {
		t.Fatalf("unexpected message:\n%s", rej.message)
	}
}

func TestCutoverGateEmptyAllowListRejectsAgents(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":[]}`)
	rej := cutoverGateRejectionFor(path, "aaaaaaaa-1111", "reload")
	if rej == nil {
		t.Fatal("expected rejection when allow_topics is empty")
	}
	if !strings.Contains(rej.message, "allow_topics") {
		t.Fatalf("unexpected message:\n%s", rej.message)
	}
	if rej := cutoverGateRejectionFor(path, "", "reload"); rej != nil {
		t.Fatalf("expected allow for human terminal, got:\n%s", rej.message)
	}
}

func TestCutoverGateCoversAllFourCommands(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["aaaaaaaa-1111"]}`)
	for _, cmd := range []string{"stop", "restart", "reload", "update"} {
		rej := cutoverGateRejectionFor(path, "cccccccc-3333", cmd)
		if rej == nil {
			t.Fatalf("expected rejection for clowder %s", cmd)
		}
		if !strings.Contains(rej.message, "clowder "+cmd) {
			t.Fatalf("rejection for %s missing command name:\n%s", cmd, rej.message)
		}
		if rej := cutoverGateRejectionFor(path, "aaaaaaaa-1111", cmd); rej != nil {
			t.Fatalf("expected allow for whitelisted %s, got:\n%s", cmd, rej.message)
		}
	}
}

func TestCutoverGateCommandScope(t *testing.T) {
	for _, cmd := range []string{"stop", "restart", "reload", "update"} {
		if !isCutoverGatedCommand(cmd) {
			t.Fatalf("expected %s to be gated", cmd)
		}
	}
	for _, cmd := range []string{"start", "serve", "status", "logs", "service", "migrate", "stopx", ""} {
		if isCutoverGatedCommand(cmd) {
			t.Fatalf("expected %q NOT to be gated", cmd)
		}
	}
}

func TestCutoverGateDefaultPathDisabledWithoutPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME override test is unix-specific")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLOWDER_DATA_PATH", "") // 隔离宿主注入：本测须走 HOME 回退锚
	t.Setenv("CLOWDER_TOPIC_ID", "cccccccc-3333")
	if rej := cutoverGateRejection("update"); rej != nil {
		t.Fatalf("expected allow when default policy file absent, got:\n%s", rej.message)
	}
}

func TestCutoverGateEnvEntryAllowsSpawnChildInheritingEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME override test is unix-specific")
	}
	home := t.TempDir()
	policyDir := filepath.Join(home, ".clowder-l")
	if err := os.MkdirAll(policyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(policyDir, "cutover.json"), []byte(`{"allow_topics":["dddddddd-4444"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLOWDER_DATA_PATH", filepath.Join(home, ".clowder-l", "clowder.db")) // 锚定临时数据目录，与 HOME 回退同策略文件
	// 模拟 spawn 子进程（spawnWaitIdleRestartHelper / restartUpdatedServerCold）
	// 原样继承父进程 env 后重新走 dispatch：env 内白名单话题 → 放行。
	t.Setenv("CLOWDER_TOPIC_ID", "dddddddd-4444")
	if rej := cutoverGateRejection("restart"); rej != nil {
		t.Fatalf("expected allow for spawned child inheriting env, got:\n%s", rej.message)
	}
	// 同一策略下未列名话题 → 拒绝。
	t.Setenv("CLOWDER_TOPIC_ID", "eeeeeeee-5555")
	if rej := cutoverGateRejection("reload"); rej == nil {
		t.Fatal("expected rejection via env entry for foreign topic")
	}
}

func TestCutoverGateFailsClosedWithoutHomeDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME override test is unix-specific")
	}
	t.Setenv("HOME", "")
	t.Setenv("CLOWDER_DATA_PATH", "") // 须清空：否则 env 锚短路，HOME 失败路径测不到
	t.Setenv("CLOWDER_TOPIC_ID", "")
	if rej := cutoverGateRejection("stop"); rej == nil {
		t.Fatal("expected fail-closed rejection when home dir is unavailable")
	}
}

func TestCutoverAuditReasonAppendsTopicOnlyInAgentContext(t *testing.T) {
	t.Setenv("CLOWDER_TOPIC_ID", "")
	if got := cutoverAuditReason("clowder reload"); got != "clowder reload" {
		t.Fatalf("human terminal reason must stay unchanged, got %q", got)
	}
	t.Setenv("CLOWDER_TOPIC_ID", " 782f0f3f-4466-4761-ba01-b5ee09f56071 ")
	want := "clowder reload [topic 782f0f3f-4466-4761-ba01-b5ee09f56071]"
	if got := cutoverAuditReason("clowder reload"); got != want {
		t.Fatalf("unexpected audit reason: got %q, want %q", got, want)
	}
}

// TestCutoverGateWiredOnlyInDispatch 结构化断言：门禁符号只允许出现在
// dispatchHostCommand 体内；runReloadCLI / runRestartCLI / rollbackUpdatedBinary /
// spawnWaitIdleRestartHelper 等内部回退链不引用门禁符号（不经 dispatch 的直调
// 天然不受影响），且 runReloadCLI 确实直调 runRestartCLI（回退链存在）。
// --force 只在 run*CLI 内部被 flag 解析消费，无法触达 dispatch 层的门禁判定。
func TestCutoverGateWiredOnlyInDispatch(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	refs := map[string]map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			set := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					set[id.Name] = true
				}
				return true
			})
			refs[fn.Name.Name] = set
		}
	}
	gateSyms := []string{"cutoverGateRejection", "isCutoverGatedCommand"}
	dispatch, ok := refs["dispatchHostCommand"]
	if !ok {
		t.Fatal("dispatchHostCommand not found")
	}
	for _, sym := range gateSyms {
		if !dispatch[sym] {
			t.Fatalf("dispatchHostCommand does not reference %s", sym)
		}
	}
	for fname, set := range refs {
		if fname == "dispatchHostCommand" {
			continue
		}
		for _, sym := range gateSyms {
			if set[sym] {
				t.Fatalf("%s must not reference gate symbol %s (gate belongs to dispatch only)", fname, sym)
			}
		}
	}
	for _, fname := range []string{"runStopCLI", "runRestartCLI", "runReloadCLI", "runUpdateCLI", "rollbackUpdatedBinary", "spawnWaitIdleRestartHelper"} {
		if _, ok := refs[fname]; !ok {
			t.Fatalf("%s not found", fname)
		}
	}
	if !refs["runReloadCLI"]["runRestartCLI"] {
		t.Fatal("expected runReloadCLI to call runRestartCLI directly (internal fallback chain)")
	}
}

func TestCutoverGateGuidanceSkipsBlankAllowEntries(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["   ","aaaaaaaa-1111"]}`)
	rej := cutoverGateRejectionFor(path, "cccccccc-3333", "reload")
	if rej == nil {
		t.Fatal("expected rejection")
	}
	if !strings.Contains(rej.message, "aaaaaaaa-1111") {
		t.Fatalf("guidance must name first non-blank topic:\n%s", rej.message)
	}
	if strings.Contains(rej.message, "allow_topics 为空") {
		t.Fatalf("should use normal branch when a non-blank entry exists:\n%s", rej.message)
	}
	if rej := cutoverGateRejectionFor(path, "aaaaaaaa-1111", "reload"); rej != nil {
		t.Fatalf("expected allow for whitelisted topic, got:\n%s", rej.message)
	}
}

func TestCutoverGateAllBlankAllowListBehavesAsEmpty(t *testing.T) {
	path := writeCutoverPolicy(t, `{"allow_topics":["  ",""]}`)
	rej := cutoverGateRejectionFor(path, "cccccccc-3333", "update")
	if rej == nil {
		t.Fatal("expected rejection")
	}
	if !strings.Contains(rej.message, "allow_topics 为空") {
		t.Fatalf("all-blank list must fall into empty-allowlist message:\n%s", rej.message)
	}
}

func TestCutoverPolicyPathPrefersDataDirAnchor(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "nested")
	t.Setenv("CLOWDER_DATA_PATH", filepath.Join(dataDir, "clowder.db"))
	path, err := defaultCutoverPolicyPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dataDir, "cutover.json"); path != want {
		t.Fatalf("policy should sit next to clowder.db: want %q, got %q", want, path)
	}
	// 方向验证：DATA_PATH 目录下的策略经默认入口生效（放行/拒绝各一次）。
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	policy := filepath.Join(dataDir, "cutover.json")
	if err := os.WriteFile(policy, []byte(`{"allow_topics":["dddddddd-4444"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOWDER_TOPIC_ID", "dddddddd-4444")
	if rej := cutoverGateRejection("reload"); rej != nil {
		t.Fatalf("expected allow via data-dir policy, got:\n%s", rej.message)
	}
	t.Setenv("CLOWDER_TOPIC_ID", "eeeeeeee-5555")
	if rej := cutoverGateRejection("reload"); rej == nil {
		t.Fatal("expected rejection via data-dir policy for foreign topic")
	}
}

func TestCutoverPolicyPathFallsBackToHomeWithoutEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("HOME override test is unix-specific")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLOWDER_DATA_PATH", "") // 显式清空宿主注入：须回退主目录锚
	path, err := defaultCutoverPolicyPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".clowder-l", "cutover.json"); path != want {
		t.Fatalf("expected home fallback %q, got %q", want, path)
	}
}
