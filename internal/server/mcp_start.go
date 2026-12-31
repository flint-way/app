package server

// MCP stdio 启动诊断层：解决 Windows 上预设「启动失败：transport closed」
// 无从下手的问题。
//
// 背景：core 的 NewStdioClient 经 mark3labs/mcp-go 拉起子进程，子进程
// stderr 被传输层环形缓冲吞掉且不经 core Client 接口暴露；子进程一启动
// 就退出（授权目录不存在、npx 下载失败、.cmd shim 参数被拆等）时，
// 前端只能看到 "mcp: stdio initialize: transport error: transport closed"。
//
// 本层在 app 侧做四件事：
//  1. 命令构造避开 Windows .cmd/.bat shim（npx.cmd -> node + npx-cli.js，
//     uvx 缺失时复用已有 uv 的 `uv tool run`），含空格路径作为单个 argv
//     元素传递，不经 cmd.exe 二次解析；
//  2. 启动前校验（运行时缺失、Filesystem 授权目录为空/不存在/相对路径），
//     预设目录失效时自动修复为工作区/文档目录并持久化；
//  3. 启动失败后用同一命令做一次诊断探针，捕获子进程 stderr 摘要；
//  4. 把原始错误翻译成人话原因 + 可操作修复，结构化存入状态供前端展示。
//
// uv 自动安装的互斥/复用/占用重试/GBK 解码也在这里。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/flint-way/core/localtools"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// mcpStartError 结构化启动错误：Message 人话原因，Hint 可操作修复，
// Detail 子进程 stderr 摘要（前端折叠展示，不进 toast）。
type mcpStartError struct {
	Code    string
	Message string
	Hint    string
	Detail  string
	cause   error
}

func (e *mcpStartError) Error() string {
	if e.Hint != "" {
		return e.Message + "。" + e.Hint
	}
	return e.Message
}

func (e *mcpStartError) Unwrap() error { return e.cause }

func asMCPStartError(err error) *mcpStartError {
	if err == nil {
		return nil
	}
	var se *mcpStartError
	if errors.As(err, &se) {
		return se
	}
	return &mcpStartError{Code: "start_failed", Message: err.Error(), cause: err}
}

// --- 控制台输出解码（Windows 中文代码页 GBK -> UTF-8） ---

// decodeConsoleOutput 把子进程输出解码为 UTF-8。Windows 中文系统上
// PowerShell/系统错误信息常以 GBK（代码页 936）输出，直接当 UTF-8
// 进 UI 会乱码。合法 UTF-8 原样返回；否则按 GBK 解码（x/text 已在
// 依赖树中）；再失败则剔除非法字节，保证永不把乱码送进 UI。
func decodeConsoleOutput(b []byte) string {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM
	if utf8.Valid(b) {
		return string(b)
	}
	if decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(b); err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	return strings.ToValidUTF8(string(b), "")
}

// --- 命令构造 ---

type stdioCommand struct {
	Command string
	Args    []string
	Note    string // 构造说明（如绕开 shim），进诊断日志
}

// commandBaseName 返回命令的逻辑名：去目录、去 .exe/.cmd/.bat 后缀、小写。
func commandBaseName(cmd string) string {
	base := filepath.Base(strings.TrimSpace(cmd))
	// Windows 路径在非 Windows 上 Base 不认反斜杠，手动兜底。
	if i := strings.LastIndexAny(base, `\/`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.ToLower(base)
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

func isBatchShim(path string) bool {
	lower := strings.ToLower(path)
	return strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")
}

// buildStdioCommand 把已解析的命令路径 + 原始参数构造成最终 argv。
// exists / resolveNode 为注入缝（单测 mock 文件系统与运行时探测）。
//
// Windows 关键点：npx 本质是 npx.cmd 批处理 shim。经 cmd.exe 转发时，
// 含空格的授权目录（如 C:\Users\...\My Documents）与含 & ^ % 的路径
// 会被批处理二次解析拆坏，子进程随即退出且 stderr 被吞。绕开 shim、
// 直接 node.exe + npx-cli.js 后，Go 的 argv 引号处理对空格路径可靠。
func buildStdioCommand(goos, resolved string, args []string, exists func(string) bool, resolveNode func() (string, bool)) stdioCommand {
	out := stdioCommand{Command: resolved, Args: append([]string(nil), args...)}
	if goos != "windows" || !isBatchShim(resolved) {
		return out
	}
	base := commandBaseName(resolved)
	cliName := map[string]string{"npx": "npx-cli.js", "npm": "npm-cli.js"}[base]
	if cliName == "" {
		return out
	}
	// 显式按 Windows 路径规则拼接（不依赖宿主 filepath，单测可在
	// 任意平台验证 Windows 构造结果）。
	dir := winDir(resolved)
	// 两种常见布局：nodejs 安装目录（node.exe 与 node_modules 同级）、
	// %APPDATA%\npm 全局 shim 目录（node_modules 在 shim 同级，node 在别处）。
	cliCandidates := []string{
		winJoin(dir, "node_modules", "npm", "bin", cliName),
		winJoin(winDir(dir), "lib", "node_modules", "npm", "bin", cliName),
	}
	var cliPath string
	for _, c := range cliCandidates {
		if exists(c) {
			cliPath = c
			break
		}
	}
	if cliPath == "" {
		return out
	}
	nodePath := winJoin(dir, "node.exe")
	if !exists(nodePath) {
		if p, ok := resolveNode(); ok {
			nodePath = p
		} else {
			return out
		}
	}
	out.Command = nodePath
	out.Args = append([]string{cliPath}, args...)
	out.Note = fmt.Sprintf("已绕开 %s 批处理 shim，改用 node 直接运行 %s（含空格路径不经 cmd.exe 二次解析）", filepath.Base(resolved), cliName)
	return out
}

// winDir / winJoin 按 Windows 反斜杠规则取目录/拼接路径。
func winDir(p string) string {
	p = strings.TrimRight(p, `\/`)
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[:i]
	}
	return p
}

func winJoin(parts ...string) string {
	return strings.Join(parts, `\`)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// resolveStdioCommand 解析 spec 命令为可执行 argv：
//   - uvx 缺失但 uv 已装（常见于 uv.exe 被占用导致安装未完成、uvx.exe
//     没落盘）时复用 `uv tool run`，不再触发重装去和占用进程打架；
//   - npx 已装但 node 缺失时直接报缺运行时，不让子进程白死一次。
func resolveStdioCommand(sp MCPServerSpec) (stdioCommand, error) {
	base := commandBaseName(sp.Command)
	if base == "uvx" {
		if p, ok := resolveCommandPath("uvx"); ok {
			return stdioCommand{Command: p, Args: append([]string(nil), sp.Args...)}, nil
		}
		if p, ok := resolveCommandPath("uv"); ok {
			return stdioCommand{
				Command: p,
				Args:    append([]string{"tool", "run"}, sp.Args...),
				Note:    "未找到 uvx，复用已安装的 uv（uv tool run 等价于 uvx），跳过重装",
			}, nil
		}
		return stdioCommand{}, missingRuntimeError(sp.Command)
	}
	resolved, ok := resolveCommandPath(sp.Command)
	if !ok {
		return stdioCommand{}, missingRuntimeError(sp.Command)
	}
	if base == "npx" || base == "npm" {
		if _, nodeOK := resolveCommandPath("node"); !nodeOK {
			return stdioCommand{}, &mcpStartError{
				Code:    "missing_runtime",
				Message: fmt.Sprintf("检测到 %s，但未检测到 Node.js（node），MCP 子进程无法运行", base),
				Hint:    "请安装 Node.js（https://nodejs.org，LTS 版即可），安装后重启应用再点重连",
			}
		}
	}
	return buildStdioCommand(runtime.GOOS, resolved, sp.Args, fileExists, func() (string, bool) {
		return resolveCommandPath("node")
	}), nil
}

func missingRuntimeError(cmd string) error {
	switch commandBaseName(cmd) {
	case "uvx", "uv":
		return &mcpStartError{
			Code:    "missing_runtime",
			Message: fmt.Sprintf("未检测到本机命令 %q（uv 运行时未安装）", cmd),
			Hint:    "点重连将自动安装 uv；也可手动在 PowerShell 执行 irm https://astral.sh/uv/install.ps1 | iex 后重启应用",
		}
	case "npx", "node", "npm":
		return &mcpStartError{
			Code:    "missing_runtime",
			Message: fmt.Sprintf("未检测到本机命令 %q（Node.js 未安装或不在 PATH）", cmd),
			Hint:    "请安装 Node.js（https://nodejs.org，LTS 版即可），安装后重启应用再点重连",
		}
	default:
		return &mcpStartError{
			Code:    "missing_runtime",
			Message: fmt.Sprintf("未检测到本机命令 %q", cmd),
			Hint:    "请确认已安装并加入系统 PATH，重启应用后点重连",
		}
	}
}

// --- Filesystem 授权目录校验与修复 ---

// filesystemArgDirs 若参数是 Filesystem MCP（包名后跟授权目录），
// 返回目录参数列表；否则 ok=false。
func filesystemArgDirs(args []string) (dirs []string, ok bool) {
	for i, a := range args {
		if strings.Contains(a, "server-filesystem") {
			for _, d := range args[i+1:] {
				if strings.HasPrefix(d, "-") {
					continue
				}
				dirs = append(dirs, d)
			}
			return dirs, true
		}
	}
	return nil, false
}

// validateAuthorizedDir 校验单个授权目录，返回人话错误（nil 表示可用）。
func validateAuthorizedDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return &mcpStartError{
			Code:    "invalid_dir",
			Message: "尚未设置授权目录，Filesystem MCP 无目录可访问",
			Hint:    "请先在应用里打开/选择一个工作区目录，再重新安装或点重连",
		}
	}
	if dir == "." || !filepath.IsAbs(dir) {
		return &mcpStartError{
			Code:    "invalid_dir",
			Message: fmt.Sprintf("授权目录 %q 不是绝对路径，子进程的工作目录不可控，无法确定授权范围", dir),
			Hint:    "请先打开/选择一个工作区目录后重新安装该预设，或在服务配置中把目录改成绝对路径",
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		return &mcpStartError{
			Code:    "invalid_dir",
			Message: fmt.Sprintf("授权目录不存在或无法访问：%s", dir),
			Hint:    "目录可能已被移动/删除；请打开一个现存的工作区目录后点重连，或重新安装该预设",
			Detail:  err.Error(),
		}
	}
	if !info.IsDir() {
		return &mcpStartError{
			Code:    "invalid_dir",
			Message: fmt.Sprintf("授权路径不是目录：%s", dir),
			Hint:    "请选择一个目录（而非文件）作为授权目录后点重连",
		}
	}
	return nil
}

// defaultAuthorizedDir 预设安装/修复时的默认授权目录：
// 当前工作区（存在时）> ~/Documents > 家目录。都不可用返回 ""。
func defaultAuthorizedDir(workDir string) string {
	if strings.TrimSpace(workDir) != "" && validateAuthorizedDir(workDir) == nil {
		return workDir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	if docs := filepath.Join(home, "Documents"); validateAuthorizedDir(docs) == nil {
		return docs
	}
	if validateAuthorizedDir(home) == nil {
		return home
	}
	return ""
}

// repairPresetFilesystemDirs 预设（documents/notes）的授权目录失效
// （"."、空、已删除）时替换为 fallback 并返回是否改动，供启动前
// 自动修复并持久化——用户点一次重连即可恢复，不必重装。
func repairPresetFilesystemDirs(sp *MCPServerSpec, fallback string) bool {
	if sp.PresetID != "documents" && sp.PresetID != "notes" {
		return false
	}
	dirs, ok := filesystemArgDirs(sp.Args)
	if !ok || fallback == "" {
		return false
	}
	changed := false
	if len(dirs) == 0 {
		sp.Args = append(sp.Args, fallback)
		return true
	}
	for i, a := range sp.Args {
		if strings.Contains(a, "server-filesystem") {
			continue
		}
		// 只处理包名之后的目录参数。
		seenPkg := false
		for _, prev := range sp.Args[:i] {
			if strings.Contains(prev, "server-filesystem") {
				seenPkg = true
			}
		}
		if !seenPkg || strings.HasPrefix(a, "-") {
			continue
		}
		if validateAuthorizedDir(a) != nil {
			sp.Args[i] = fallback
			changed = true
		}
	}
	return changed
}

// validateStdioSpec 启动前校验：Filesystem 授权目录逐个校验。
// 非 Filesystem 服务不做目录假设，直接放行。
func validateStdioSpec(sp MCPServerSpec) error {
	dirs, ok := filesystemArgDirs(sp.Args)
	if !ok {
		return nil
	}
	if len(dirs) == 0 {
		return validateAuthorizedDir("")
	}
	for _, d := range dirs {
		if err := validateAuthorizedDir(d); err != nil {
			return err
		}
	}
	return nil
}

// --- 失败诊断探针：捕获子进程 stderr ---

var mcpProbeTimeout = 15 * time.Second

type boundedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if remain := b.limit - b.buf.Len(); remain > 0 {
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// quoteArgForDisplay 仅用于日志展示的引号（不参与实际执行）。
func quoteArgForDisplay(a string) string {
	if a == "" || strings.ContainsAny(a, " \t\"'&^%") {
		return fmt.Sprintf("%q", a)
	}
	return a
}

func commandLineForDisplay(cmd stdioCommand) string {
	parts := []string{quoteArgForDisplay(cmd.Command)}
	for _, a := range cmd.Args {
		parts = append(parts, quoteArgForDisplay(a))
	}
	return strings.Join(parts, " ")
}

// probeStdioFailure 启动失败后用同一 argv 再跑一次子进程（stdin 立即
// EOF），捕获 stderr。启动即退出的子进程会以同样原因退出并留下日志；
// 若探针超时仍存活，说明子进程本身能跑，问题更可能在握手/下载耗时。
// 返回解码后的 stderr（可能为空）与探针说明。
func probeStdioFailure(ctx context.Context, cmd stdioCommand, env []string) (stderrText, note string) {
	probeCtx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()
	c := exec.CommandContext(probeCtx, cmd.Command, cmd.Args...)
	c.Env = append(os.Environ(), env...)
	c.Stdin = strings.NewReader("")
	stderr := &boundedBuffer{limit: 32 * 1024}
	stdout := &boundedBuffer{limit: 8 * 1024}
	c.Stderr = stderr
	c.Stdout = stdout
	// 探针超时整树强杀，防 npx/uvx 孙进程孤儿。
	tree := localtools.PrepareProcessTree(c)
	c.WaitDelay = 2 * time.Second
	err := c.Start()
	if err == nil {
		_ = tree.Attach()
		err = c.Wait()
		tree.Release()
	}
	stderrText = strings.TrimSpace(decodeConsoleOutput(stderr.buf.Bytes()))
	switch {
	case probeCtx.Err() == context.DeadlineExceeded:
		note = fmt.Sprintf("诊断探针运行 %s 仍未退出（子进程能启动，可能是首次下载包耗时或握手无响应）", mcpProbeTimeout)
	case err != nil:
		note = "诊断探针子进程退出：" + err.Error()
	default:
		note = "诊断探针子进程正常退出（stdin EOF），未复现启动失败"
	}
	if stderrText == "" {
		// 有些工具把错误打到 stdout，兜底带上（截断）。
		if out := strings.TrimSpace(decodeConsoleOutput(stdout.buf.Bytes())); out != "" {
			stderrText = tailString(out, 2000)
		}
	}
	return stderrText, note
}

func tailString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "…" + s[len(s)-max:]
}

func firstMeaningfulLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return tailString(line, 220)
		}
	}
	return ""
}

// classifyStdioFailure 把原始错误 + 子进程 stderr 翻译成人话。
func classifyStdioFailure(sp MCPServerSpec, cmd stdioCommand, cause error, stderrText, probeNote string) *mcpStartError {
	raw := ""
	if cause != nil {
		raw = cause.Error()
	}
	hay := strings.ToLower(raw + "\n" + stderrText)
	detailParts := []string{"启动命令：" + commandLineForDisplay(cmd)}
	if cmd.Note != "" {
		detailParts = append(detailParts, cmd.Note)
	}
	if stderrText != "" {
		detailParts = append(detailParts, "子进程 stderr：\n"+tailString(stderrText, 4000))
	} else {
		detailParts = append(detailParts, "子进程未输出 stderr 日志")
	}
	if probeNote != "" {
		detailParts = append(detailParts, probeNote)
	}
	detailParts = append(detailParts, "原始错误："+raw)
	detail := strings.Join(detailParts, "\n")

	mk := func(code, msg, hint string) *mcpStartError {
		return &mcpStartError{Code: code, Message: msg, Hint: hint, Detail: detail, cause: cause}
	}
	switch {
	case containsAny(hay, "being used by another process", "另一个程序正在使用", "os error 32", "sharing violation"):
		return mk("file_busy",
			"MCP 子进程需要的文件正被另一个程序占用，启动被拦截",
			"请关闭可能占用该文件的程序（或等其他 MCP 服务启动完成）后点重连；若反复出现，重启应用再试")
	case containsAny(hay, "enotfound", "etimedout", "econnreset", "econnrefused", "getaddrinfo", "fetch failed", "network", "registry.npmjs", "unable to connect", "connection timed out", "dns"):
		return mk("network",
			"MCP 子进程下载/连接网络失败（首次启动需联网下载包）",
			"请检查网络与代理设置后点重连；公司网络下可配置 npm/uv 镜像源再试")
	case containsAny(hay, "npm error code e404", "404 not found", "no matching distribution", "could not find a version"):
		return mk("package_not_found",
			"MCP 包下载失败：包不存在或当前镜像源没有该版本",
			"请检查网络/镜像源后点重连；若是自定义服务，请核对包名拼写")
	case containsAny(hay, "does not exist", "no such file or directory", "not a directory", "enoent"):
		if _, isFS := filesystemArgDirs(sp.Args); isFS {
			return mk("invalid_dir",
				"Filesystem MCP 的授权目录不存在或不可访问，子进程启动后立即退出",
				"请打开一个现存的工作区目录后点重连，或重新安装该预设重新选择目录")
		}
		return mk("child_exit",
			"MCP 子进程找不到所需文件，启动后立即退出："+firstMeaningfulLine(stderrText),
			"请核对服务配置中的命令与路径后点重连，详情见下方日志")
	case containsAny(hay, "eacces", "eperm", "access is denied", "permission denied", "拒绝访问"):
		return mk("permission",
			"MCP 子进程无权限访问所需文件/目录，启动被拦截",
			"请检查授权目录权限与杀毒软件拦截记录，换一个有权限的目录后点重连")
	case containsAny(hay, "cannot find module", "module_not_found", "is not recognized as an internal or external command", "不是内部或外部命令"):
		return mk("runtime_broken",
			"本机运行时不完整（子进程找不到依赖模块/命令）",
			"请重装 Node.js（https://nodejs.org）或 uv 后重启应用，再点重连")
	case containsAny(hay, "context deadline exceeded", "deadline exceeded", "timeout", "timed out"):
		return mk("timeout",
			"MCP 子进程启动超时（首次启动要下载包，慢网络下容易超时）",
			"请稍后点重连（包下载后有缓存，第二次通常很快）；仍超时请检查网络/代理")
	default:
		msg := "MCP 子进程启动后立即退出，未完成握手"
		if line := firstMeaningfulLine(stderrText); line != "" {
			msg += "：" + line
		}
		return mk("child_exit", msg,
			"请点重连重试；仍失败请展开下方日志查看子进程输出，或检查本机运行时（Node.js / uv）是否正常")
	}
}

// --- uv 自动安装：复用 / 互斥 / 占用重试 / 备用目录 ---

// uvInstallMu 串行化 uv 安装：多个 MCP 同时需要 uv 时只装一次，
// 后到者等锁后先复检复用，不重复跑安装器。
var uvInstallMu sync.Mutex

// managedUVDir 应用自管的 uv 备用安装目录（默认目录被占用时的落点，
// 不去替换被锁文件；resolveCommandPath 会探测这里）。
func managedUVDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "flintway", "bin")
}

// findUsableUV 找已装且可运行的 uvx/uv。uv.exe 正被其他进程使用时
// 依然可执行（占用只影响覆盖写入），故以 --version 实测为准。
func findUsableUV(ctx context.Context) (string, bool) {
	for _, name := range []string{"uvx", "uv"} {
		p, ok := resolveCommandPath(name)
		if !ok {
			continue
		}
		verCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := exec.CommandContext(verCtx, p, "--version").CombinedOutput()
		cancel()
		if err == nil && strings.Contains(strings.ToLower(decodeConsoleOutput(out)), "uv") {
			return p, true
		}
	}
	return "", false
}

// isFileBusyOutput 识别安装器输出中的「文件被占用」信号（中英文）。
func isFileBusyOutput(s string) bool {
	lower := strings.ToLower(s)
	return containsAny(lower,
		"being used by another process",
		"another process",
		"sharing violation",
		"os error 32",
		"另一个程序正在使用",
		"正被另一进程使用",
		"进程无法访问",
		"文件正在使用",
	) || (containsAny(lower, "access is denied", "拒绝访问") && containsAny(lower, "uv.exe", "uvx.exe", ".local"))
}

type uvInstallDeps struct {
	reuse      func(ctx context.Context) (string, bool)
	run        func(ctx context.Context, installDir string) (output string, err error)
	sleep      func(ctx context.Context, d time.Duration) error
	managedDir func() string
}

var uvBusyRetryDelays = []time.Duration{2 * time.Second, 5 * time.Second}

// installUVWithDeps 安装流程（deps 注入便于单测占用重试与互斥）：
//  1. 已有可用 uv 直接复用，绝不重装；
//  2. 默认目录安装失败且是文件被占用：等待重试（占用进程可能只是
//     另一个 MCP 正在启动），每次重试前先复检复用；
//  3. 仍被占用：改装到应用自管目录（UV_INSTALL_DIR），绕开被锁文件，
//     不做覆盖替换；
//  4. 仍失败：人话提示关占用程序/稍后重试，详情为解码后的安装日志。
func installUVWithDeps(ctx context.Context, deps uvInstallDeps) (string, error) {
	if p, ok := deps.reuse(ctx); ok {
		return p, nil
	}
	var lastOut string
	var lastErr error
	for attempt := 0; attempt <= len(uvBusyRetryDelays); attempt++ {
		if attempt > 0 {
			if err := deps.sleep(ctx, uvBusyRetryDelays[attempt-1]); err != nil {
				return "", err
			}
			if p, ok := deps.reuse(ctx); ok {
				return p, nil
			}
		}
		out, err := deps.run(ctx, "")
		lastOut, lastErr = out, err
		if err == nil {
			if p, ok := deps.reuse(ctx); ok {
				return p, nil
			}
			return "", &mcpStartError{
				Code:    "uv_install_failed",
				Message: "uv 安装命令已执行，但未找到可用的 uvx/uv 可执行文件",
				Hint:    "请重启应用后点重连；仍失败请手动安装 uv（https://docs.astral.sh/uv/）",
				Detail:  tailString(strings.TrimSpace(out), 4000),
			}
		}
		if !isFileBusyOutput(out) && !isFileBusyOutput(err.Error()) {
			break // 非占用类失败（如网络）不盲目重试，走下方统一报错/备用目录判断
		}
	}
	if isFileBusyOutput(lastOut) || (lastErr != nil && isFileBusyOutput(lastErr.Error())) {
		// 默认目录的 uv.exe 被占用：装到自管目录绕开，不替换被锁文件。
		if dir := deps.managedDir(); dir != "" {
			out, err := deps.run(ctx, dir)
			if err == nil {
				if p, ok := deps.reuse(ctx); ok {
					return p, nil
				}
				// reuse 探测不到时直接查自管目录落点。
				for _, name := range []string{"uvx", "uv"} {
					candidate := filepath.Join(dir, name)
					if runtime.GOOS == "windows" {
						candidate += ".exe"
					}
					if fileExists(candidate) {
						return candidate, nil
					}
				}
			}
			lastOut, lastErr = out, err
		}
		return "", &mcpStartError{
			Code:    "uv_busy",
			Message: "uv 自动安装失败：uv.exe 正被另一个程序使用，无法写入",
			Hint:    "请关闭正在使用 uv 的程序（或其他正在启动的 MCP 服务），稍后点重连；也可重启应用后再试",
			Detail:  tailString(strings.TrimSpace(lastOut), 4000),
			cause:   lastErr,
		}
	}
	return "", &mcpStartError{
		Code:    "uv_install_failed",
		Message: "uv 自动安装失败",
		Hint:    "请检查网络后点重连；也可手动安装 uv（PowerShell：irm https://astral.sh/uv/install.ps1 | iex）后重启应用",
		Detail:  tailString(strings.TrimSpace(lastOut), 4000),
		cause:   lastErr,
	}
}

// runUVInstaller 真正执行官方安装脚本。installDir 非空时经
// UV_INSTALL_DIR 指定落点并禁止改 PATH；PowerShell 先切 UTF-8 输出，
// 原生错误信息再经 GBK 解码兜底，乱码不进 UI。
func runUVInstaller(ctx context.Context, installDir string) (string, error) {
	installCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(installCtx, "powershell.exe",
			"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "ByPass",
			"-Command", "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; $OutputEncoding = [System.Text.Encoding]::UTF8; irm https://astral.sh/uv/install.ps1 | iex",
		)
	} else {
		cmd = exec.CommandContext(installCtx, "sh", "-c", "curl -LsSf https://astral.sh/uv/install.sh | sh")
	}
	env := os.Environ()
	if installDir != "" {
		_ = os.MkdirAll(installDir, 0o755)
		env = append(env,
			"UV_INSTALL_DIR="+installDir,
			"INSTALLER_NO_MODIFY_PATH=1",
			"UV_NO_MODIFY_PATH=1",
		)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return decodeConsoleOutput(out), err
}

func installUVRuntime(ctx context.Context) (string, error) {
	uvInstallMu.Lock()
	defer uvInstallMu.Unlock()
	return installUVWithDeps(ctx, uvInstallDeps{
		reuse:      findUsableUV,
		run:        runUVInstaller,
		managedDir: managedUVDir,
		sleep: func(ctx context.Context, d time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d):
				return nil
			}
		},
	})
}

// mcpSelfCheck 安装后立即试启动的自检结果，随 install 响应返回，
// 前端据此区分「装好且可用」与「装好但启动失败（附人话原因）」。
type mcpSelfCheck struct {
	Checked    bool   `json:"checked"`
	OK         bool   `json:"ok"`
	ToolsCount int    `json:"tools_count,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Error      string `json:"error,omitempty"`
	ErrorHint  string `json:"error_hint,omitempty"`
}

func selfCheckFromStart(st MCPServerStatus, err error) mcpSelfCheck {
	if err == nil {
		return mcpSelfCheck{Checked: true, OK: true, ToolsCount: st.ToolsCount}
	}
	se := asMCPStartError(err)
	return mcpSelfCheck{
		Checked: true, OK: false,
		ErrorCode: se.Code, Error: se.Error(), ErrorHint: se.Hint,
	}
}
