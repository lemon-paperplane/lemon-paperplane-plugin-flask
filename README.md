# lemon-paperplane-plugin-flask

Lemon Paperplane 的 Flask 插件（依赖 python 插件）。

- 识别 `Flask(__name__)` 应用与 `create_app` 工厂，生成 `python -m flask --app <模块> run --port <port> --debug`（Flask 2.2 以前用 FLASK_APP / FLASK_DEBUG 环境变量）。
- `__main__` 里在 `app.run` 之前还做了初始化（或用 socketio.run）时，优先直接运行脚本。
- 识别「Running on http://127.0.0.1:5000」；诊断端口占用（含 macOS 隔空播放占用 5000）、找不到应用、导入错误。

构建：`./build.sh`；测试：`go test ./...`。
