package flask

import "testing"

func TestAnalyze(t *testing.T) {
	m := analyzeModule("testdata/fl1", nil)
	if len(m.Apps) != 1 || m.Apps[0].Target != "app" || len(m.Scripts) != 0 {
		t.Fatalf("fl1 = %+v", m)
	}
	m = analyzeModule("testdata/fl2", nil)
	if len(m.Apps) != 1 || m.Apps[0].Target != "server:server" {
		t.Fatalf("fl2 apps = %+v", m.Apps)
	}
	if len(m.Scripts) != 1 || m.Scripts[0].Port != 7000 {
		t.Fatalf("fl2 scripts = %+v（__main__ 里先 init_db 再 run，应优先运行脚本）", m.Scripts)
	}
	m = analyzeModule("testdata/fl3", nil)
	if len(m.Apps) != 1 || m.Apps[0].Target != "myapp" || !m.Apps[0].Factory {
		t.Fatalf("fl3 apps = %+v", m.Apps)
	}
}

func TestManifest(t *testing.T) {
	m := loadManifest(t)
	if got := matchURL(m, " * Running on http://127.0.0.1:5000"); got != "http://127.0.0.1:5000" {
		t.Errorf("url = %q", got)
	}
	if got := matchURL(m, " * Running on http://0.0.0.0:5000/ (Press CTRL+C to quit)"); got != "http://127.0.0.1:5000" {
		t.Errorf("url = %q", got)
	}
	if mm := matchRule(t, m, "flask.port-in-use", "Port 5000 is in use by another program. Either identify and stop that program, or start the server with a different port."); mm != nil && mm[1] != "5000" {
		t.Errorf("port = %q", mm[1])
	}
	matchRule(t, m, "flask.airplay-port", "On macOS, try disabling the 'AirPlay Receiver' service from System Preferences -> General -> AirDrop & Handoff.")
	matchRule(t, m, "flask.no-app", "Error: Could not locate a Flask application. Use the 'flask --app' option, 'FLASK_APP' environment variable, or a 'wsgi.py' or 'app.py' file in the current directory.")
	matchRule(t, m, "flask.import-error", "Error: While importing 'app', an ImportError was raised:")
}
