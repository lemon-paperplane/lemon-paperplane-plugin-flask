// paperplane-plugin-flask 是 Flask 插件的独立可执行入口。
package main

import (
	sdk "github.com/lemon-paperplane/lemon-paperplane-main/lemon-paperplane-main-plugin-sdk"
	flask "github.com/lemon-paperplane/lemon-paperplane-plugin-flask/plugin"
)

func main() { sdk.Serve(flask.New()) }
