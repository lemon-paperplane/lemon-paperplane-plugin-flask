// Package flask 是 Lemon Paperplane 的 Flask 插件：识别 Flask 应用（Flask(__name__) 实例或 create_app 工厂），
// 用 flask run 运行（或直接运行自己调用 app.run 并做了额外初始化的入口脚本），诊断常见报错。
// 解释器与虚拟环境由 python 插件负责（服务 resolveEnv）。
package flask

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	sdk "github.com/lemon-paperplane/lemon-paperplane-main/lemon-paperplane-main-plugin-sdk"
)

const defaultPort = 5000

// Plugin 实现 Detector、Analyzer、RunPreparer、Diagnoser。
type Plugin struct{}

// pluginID 是本插件 id。
const pluginID = "flask"

// New 创建插件实例。
func New() any { return &Plugin{} }

var (
	importFlaskRe = regexp.MustCompile(`(?m)^\s*(?:from\s+flask[\s.]|import\s+flask\b)`)
	appDefRe      = regexp.MustCompile(`(?m)^([A-Za-z_]\w*)\s*(?::\s*[\w.\[\]]+\s*)?=\s*(?:flask\.)?Flask\(`)
	factoryRe     = regexp.MustCompile(`(?m)^def\s+([A-Za-z_]\w*)\s*\([^)]*\)\s*(?:->\s*[\w.]+\s*)?:`)
	appRunRe      = regexp.MustCompile(`\b(?:app|application|socketio|[A-Za-z_]\w*)\.run\s*\(`)
	stmtLineRe    = regexp.MustCompile(`(?m)^\s+[^#\s].*$`)
)

// Detect：依赖里有 flask，或根目录 .py 导入了 flask。
func (p *Plugin) Detect(ctx *sdk.Context, d *sdk.DetectParams) (*sdk.DetectResult, error) {
	deps := pythonFacetDeps(d.Facets)
	declared := deps["flask"]
	rootUse := false
	var scripts []any
	for _, f := range scanPy(d.Dir, 0, 40) {
		if importFlaskRe.MatchString(f.Text) || appDefRe.MatchString(f.Text) {
			rootUse = true
			if prefersScript(f.Text) {
				scripts = append(scripts, f.Rel)
			}
		}
	}
	if !rootUse && declared && !hasRootPy(d.Files) {
		rootUse = true // 常见布局：app/__init__.py 里 create_app，根目录没有 .py
	}
	if !declared && !rootUse {
		return &sdk.DetectResult{}, nil
	}
	data := map[string]any{}
	if rootUse {
		data["category"] = "framework"
	}
	if len(scripts) > 0 {
		data["scripts"] = scripts
	}
	return &sdk.DetectResult{Facets: []sdk.Facet{{ID: "flask", Data: data}}}, nil
}

func hasRootPy(files []string) bool {
	for _, f := range files {
		if strings.HasSuffix(f, ".py") {
			return true
		}
	}
	return false
}

// prefersScript：__main__ 块里除了 app.run(...) 还做了别的事（建表、注册蓝图、socketio.run），直接运行脚本才能复现。
func prefersScript(text string) bool {
	block := mainBlock(text)
	if block == "" || !appRunRe.MatchString(block) {
		return false
	}
	if strings.Contains(block, "socketio.run") {
		return true
	}
	return len(stmtLineRe.FindAllString(block, -1)) > 1
}

// app 是一个识别到的 Flask 应用。
type app struct {
	Target  string `json:"target"` // 传给 --app / FLASK_APP 的值，如 app、hello:server、myapp:create_app()
	File    string `json:"file"`
	Factory bool   `json:"factory,omitempty"`
}

type script struct {
	File string `json:"file"`
	Port int    `json:"port,omitempty"`
}

// Model 是 flask 插件模型。
type Model struct {
	Apps    []app    `json:"apps,omitempty"`
	Scripts []script `json:"scripts,omitempty"`
	Version string   `json:"version,omitempty"`
}

// analyzeModule 扫描应用与入口脚本；env 是工程级环境变量，与 .env 一起用于推断端口（工程设置优先）。
func analyzeModule(dir string, env map[string]string) *Model {
	m := &Model{}
	dotenv := sdk.MergeEnv(readDotenv(filepath.Join(dir, ".env")), env)
	for _, f := range scanPy(dir, 4, 600) {
		if !strings.Contains(f.Text, "Flask") {
			continue
		}
		mod, _ := importPath(f.Rel)
		if mod == "" {
			continue
		}
		if am := appDefRe.FindStringSubmatch(f.Text); am != nil {
			target := mod
			if am[1] != "app" && am[1] != "application" {
				target = mod + ":" + am[1]
			}
			m.Apps = append(m.Apps, app{Target: target, File: f.Rel})
		} else if strings.Contains(f.Text, "Flask(") {
			// 工厂函数：create_app / make_app 由 Flask 自动发现，其他名字显式写成 module:name()
			for _, fm := range factoryRe.FindAllStringSubmatch(f.Text, -1) {
				name := fm[1]
				if strings.Contains(name, "app") {
					target := mod
					if name != "create_app" && name != "make_app" {
						target = mod + ":" + name + "()"
					}
					m.Apps = append(m.Apps, app{Target: target, File: f.Rel, Factory: true})
					break
				}
			}
		}
		if prefersScript(f.Text) {
			block := mainBlock(f.Text)
			port := guessPort(dir, f, block, dotenv)
			m.Scripts = append(m.Scripts, script{File: f.Rel, Port: port})
		}
	}
	rank := func(file string) int {
		r := strings.Count(file, "/") * 10
		switch filepath.Base(file) {
		case "app.py", "__init__.py":
		case "main.py", "wsgi.py", "server.py", "run.py":
			r++
		default:
			r += 5
		}
		return r
	}
	sort.SliceStable(m.Apps, func(i, j int) bool { return rank(m.Apps[i].File) < rank(m.Apps[j].File) })
	sort.SliceStable(m.Scripts, func(i, j int) bool { return rank(m.Scripts[i].File) < rank(m.Scripts[j].File) })
	return m
}

// isMainFramework：flask facet 被标成主框架，或 python 插件没有生成任何入口。
func isMainFramework(module *sdk.ModuleInfo) bool {
	if f := module.Facet("flask"); f != nil && f.Data != nil {
		if c, _ := f.Data["category"].(string); c == "framework" {
			return true
		}
	}
	var pm struct {
		Entries int `json:"entries"`
	}
	return module.Model("python", &pm) && pm.Entries == 0
}

// Analyze 生成运行配置。
func (p *Plugin) Analyze(ctx *sdk.Context, in *sdk.AnalyzeParams) (*sdk.AnalyzeResult, error) {
	if !in.Module.HasFacet("flask") {
		return &sdk.AnalyzeResult{}, nil // 插件因 python facet 被拉起，但本模块不是 flask 工程
	}
	m := analyzeModule(in.Module.Dir, in.Env)
	var pm pythonModel
	in.Module.Model("python", &pm)
	m.Version = installedVersion(pm.Venv, "flask")
	res := &sdk.AnalyzeResult{}
	res.Model, _ = json.Marshal(m)
	if m.Version != "" {
		res.Info = append(res.Info, sdk.InfoItem{Label: "Flask", Value: shortVersion(m.Version), Icon: "icons/flask.svg"})
	} else {
		res.Info = append(res.Info, sdk.InfoItem{Label: ctx.T("info.framework"), Value: "Flask", Icon: "icons/flask.svg"})
	}
	opts := []sdk.Option{} // 没有选项也输出 []，不能是 null（界面按数组解析）
	for _, a := range m.Apps {
		opts = append(opts, sdk.Option{Value: a.Target, Label: a.Target})
	}
	res.OptionValues = map[string][]sdk.Option{"flask.apps": opts}
	defaultSet := !isMainFramework(&in.Module)
	for _, s := range m.Scripts {
		cfg := sdk.RunConfiguration{
			ID:       sdk.StableID("flask-app", "script", s.File),
			Name:     strings.TrimSuffix(filepath.Base(s.File), ".py"),
			Type:     "flask-app",
			Options:  map[string]any{"mode": "script", "script": s.File},
			Priority: 110,
			Source:   "auto",
		}
		if s.Port > 0 {
			cfg.Options["port"] = s.Port
		}
		if !defaultSet {
			cfg.Default, defaultSet = true, true
		}
		res.RunConfigurations = append(res.RunConfigurations, cfg)
	}
	for i, a := range m.Apps {
		cfg := sdk.RunConfiguration{
			ID:       sdk.StableID("flask-app", "flask", a.Target),
			Name:     "flask " + a.Target,
			Type:     "flask-app",
			Options:  map[string]any{"mode": "flask", "app": a.Target, "host": "127.0.0.1", "port": defaultPort, "debug": true},
			Priority: 100 - i,
			Source:   "auto",
		}
		if !defaultSet {
			cfg.Default, defaultSet = true, true
		}
		res.RunConfigurations = append(res.RunConfigurations, cfg)
		if i >= 4 {
			break
		}
	}
	res.RunConfigurations = append(res.RunConfigurations, ideConfigs(in)...)
	return res, nil
}

// ideConfigs 转换 PyCharm 的 Flask 运行配置（Python.Flask）。
func ideConfigs(in *sdk.AnalyzeParams) []sdk.RunConfiguration {
	var out []sdk.RunConfiguration
	for _, c := range in.IdeConfigs {
		if c.Source != "idea" || c.Type != "Python.Flask" {
			continue
		}
		target := c.Options["target"]
		if target == "" {
			continue
		}
		target = strings.ReplaceAll(target, "$PROJECT_DIR$", in.Project.Root)
		if strings.HasSuffix(target, ".py") {
			if rel, err := filepath.Rel(in.Module.Dir, target); err == nil && !strings.HasPrefix(rel, "..") {
				if mod, _ := importPath(filepath.ToSlash(rel)); mod != "" {
					target = mod
				}
			}
		}
		opts := map[string]any{"mode": "flask", "app": target, "host": "127.0.0.1", "port": defaultPort, "debug": c.Options["flaskDebug"] == "true"}
		if a := c.Options["additionalOptions"]; a != "" {
			opts["args"] = a
		}
		out = append(out, sdk.RunConfiguration{ID: sdk.StableID("idea", c.Type, c.Name), Name: c.Name, Type: "flask-app", Options: opts, Env: c.Env, Source: "idea", Priority: 120})
	}
	return out
}

// PrepareRun 准备 flask-app。
func (p *Plugin) PrepareRun(ctx *sdk.Context, in *sdk.PrepareRunParams) (*sdk.LaunchSpec, error) {
	opts := in.Config.Options
	r, err := resolvePython(ctx, in.Module, in.Toolchains, in.Env, in.RunID, true, envFileOpt(opts))
	if err != nil {
		return nil, err
	}
	env := r.Env
	for k, v := range optEnv(opts) {
		env[k] = v
	}
	spec := &sdk.LaunchSpec{Command: r.Python, Cwd: workingDir(in.Module.Dir, opts, in.Module.Dir), Env: env, PathPrepend: r.PathPrepend}
	extra := sdk.SplitArgs(sdk.OptString(opts, "args", ""))
	if sdk.OptString(opts, "mode", "flask") == "script" {
		s := sdk.OptString(opts, "script", "")
		if s == "" {
			return nil, sdk.UserError("%s", ctx.T("err.noScript"))
		}
		if !filepath.IsAbs(s) {
			s = filepath.Join(in.Module.Dir, s)
		}
		spec.Args = append([]string{s}, extra...)
		if port := optInt(opts, "port", 0); port > 0 {
			spec.Ports = []int{port}
		}
		return spec, nil
	}
	target := sdk.OptString(opts, "app", "")
	if target == "" {
		if m := analyzeModule(in.Module.Dir, nil); len(m.Apps) > 0 {
			target = m.Apps[0].Target
		} else {
			return nil, sdk.UserError("%s", ctx.T("err.noApp"))
		}
	}
	host := sdk.OptString(opts, "host", "127.0.0.1")
	port := optInt(opts, "port", defaultPort)
	debug := sdk.OptBool(opts, "debug", true)
	// FLASK_APP / FLASK_DEBUG 对所有 Flask 版本都有效；2.2 起才有 --app / --debug
	env["FLASK_APP"] = target
	if debug {
		env["FLASK_DEBUG"] = "1"
	} else {
		env["FLASK_DEBUG"] = "0"
	}
	var args []string
	if newCLI(r.Venv) {
		args = []string{"-m", "flask", "--app", target, "run", "--host", host, "--port", strconv.Itoa(port)}
		if debug {
			args = append(args, "--debug")
		}
	} else {
		args = []string{"-m", "flask", "run", "--host", host, "--port", strconv.Itoa(port)}
	}
	spec.Args = append(args, extra...)
	spec.Ports = []int{port}
	return spec, nil
}

// newCLI：环境里的 Flask ≥ 2.2（支持 --app / --debug）。不确定时用环境变量方式。
func newCLI(venv string) bool {
	v := installedVersion(venv, "flask")
	return v != "" && sdk.MatchVersion(">=2.2", v)
}

var addrInUseRe = regexp.MustCompile(`Address already in use|\[Errno (?:48|98)\]|\[WinError 10048\]`)

// Diagnose：端口被占用但日志没写端口号时，用运行配置的端口。
func (p *Plugin) Diagnose(ctx *sdk.Context, in *sdk.DiagnoseParams) (*sdk.DiagnoseResult, error) {
	if !in.Module.HasFacet("flask") {
		return &sdk.DiagnoseResult{}, nil
	}
	for _, d := range in.Matched {
		if strings.Contains(d.RuleID, "port") && len(d.Fixes) > 0 {
			return &sdk.DiagnoseResult{}, nil
		}
	}
	return &sdk.DiagnoseResult{Diagnoses: portDiagnoses(ctx, in, defaultPort, addrInUseRe)}, nil
}
