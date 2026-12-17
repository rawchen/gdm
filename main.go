package main

import (
	"embed"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

// Version 应用版本号
const Version = "0.1.0"

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "GDM",
		Width:     1400,
		Height:    850,
		MinWidth:  920,
		MinHeight: 560,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		BackgroundColour: &options.RGBA{R: 24, G: 26, B: 31, A: 1},
	})
	if err != nil {
		println("GDM 启动失败:", err.Error())
	}
}
