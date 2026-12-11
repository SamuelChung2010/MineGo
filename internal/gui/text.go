package gui

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/SamuelChung2010/MineGo/core/event"
)

const (
	taskKindInstall = "install"
	taskKindLaunch  = "launch"
)

// expectedTaskStages lists the normal stages of each task kind in order.
// Optional stages ("resolve", "java-runtime") are omitted here and shown only
// once Core reports them.
var expectedTaskStages = map[string][]string{
	taskKindInstall: {"plan", "download", "post-process"},
	taskKindLaunch:  {"plan", "download", "post-process", "java", "launch"},
}

// stageLabels names Core's task stages as users read them. A stage that is
// not listed (Fake Core's, or a new one) shows as Core names it.
var stageLabels = map[string]string{
	"resolve":      "解析版本信息",
	"plan":         "生成安装计划",
	"download":     "下载游戏文件",
	"post-process": "整理游戏文件",
	"java":         "准备 Java 运行时",
	"java-runtime": "下载 Java 运行时",
	"launch":       "启动游戏进程",
}

func stageLabel(stage string) string {
	if l, ok := stageLabels[stage]; ok {
		return l
	}
	return stage
}

// errorHints say in plain words what a failure code means for the user and
// what to try. Core's own message stays visible next to the hint.
var errorHints = map[string]string{
	"download.network":        "网络连接失败，请检查网络或代理设置",
	"download.http":           "网络连接失败，请检查网络或代理设置",
	"meta.network":            "网络连接失败，请检查网络或代理设置",
	"meta.http_error":         "网络连接失败，请检查网络或代理设置",
	"java.http":               "网络连接失败，请检查网络或代理设置",
	"download.stall":          "下载速度过慢或停滞，请检查网络后重试",
	"download.slow":           "下载速度过慢或停滞，请检查网络后重试",
	"download.checksum":       "文件校验失败，请重试",
	"download.size":           "文件校验失败，请重试",
	"meta.invalid_checksum":   "文件校验失败，请重试",
	"java.checksum":           "文件校验失败，请重试",
	"meta.version_not_found":  "找不到该版本",
	"launch.start_failed":     "无法启动游戏进程",
	"launch.job_failed":       "无法启动游戏进程",
	"launch.exited":           "游戏异常退出",
	"launch.killed":           "游戏进程被终止",
	"launch.signaled":         "游戏进程被终止",
	"task.panic":              "启动器内部错误",
	"core.not-implemented":    "此功能尚未完成",
	"content.no-download-url": "作者不允许第三方下载，请前往项目页手动下载",
	"content.world-required":  "安装数据包前请先选择目标存档",
	"content.world-not-found": "找不到目标存档",
	"content.bad-type":        "资源类型不匹配",
	"modpack.bad-file":        "整合包文件格式不受支持",
	"modpack.not-found":       "找不到该整合包文件",
}

// errorHint returns the hint for a failure code, or "".
func errorHint(code string) string { return errorHints[code] }

// describeFailure is the one-line reason a user reads for a failure: the hint
// for its code, or Core's message when the code has none.
func describeFailure(code, msg string) string {
	if h := errorHint(code); h != "" {
		return h
	}
	if msg == "" {
		return "未知错误"
	}
	return msg
}

// versionsTimeoutText is shown when the version list did not arrive in time.
const versionsTimeoutText = "请求超时，请检查网络或代理设置后点「刷新列表」重试"

// describeVersionsError explains why the version list could not be loaded.
func describeVersionsError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return versionsTimeoutText
	}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		if h := errorHint(coded.ErrorCode()); h != "" {
			return h + "（" + err.Error() + "）"
		}
	}
	return err.Error()
}

// exitStatus finds the exit code in a game.exited message: "exit status 1"
// from Core, "exit 0" elsewhere (docs/TESTING.md §7).
var exitStatus = regexp.MustCompile(`\bexit (?:status )?(-?\d+)\b`)

// exitedCleanly reports whether a game.exited event says the game exited
// with code 0 and carries no Err. A missing code counts as a failure.
func exitedCleanly(e event.Event) bool {
	m := exitStatus.FindStringSubmatch(e.Message)
	if e.Err != nil || m == nil {
		return false
	}
	code, err := strconv.Atoi(m[1])
	return err == nil && code == 0
}

func isGameEvent(k event.Kind) bool {
	return k == event.GameStarted || k == event.GameLog || k == event.GameExited
}

// Task #52: BMCLAPI download source attribution shown on game and loader download pages.
const downloadSourceAttribution = "下载来源：BMCLAPI（bangbang93，bmclapidoc.bangbang93.com），失败时自动回退官方源"

// Task #53: MCIM data source attribution shown on community content search and detail pages.
const communitySourceAttribution = "数据来源：MCIM（Modrinth / CurseForge 镜像）"
