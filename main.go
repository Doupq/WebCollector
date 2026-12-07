package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[CollectionProgressEvent](CollectionProgressEventName)
}

func main() {
	collectionService := NewCollectionService()
	app := application.New(application.Options{
		Name:        "WebCollector",
		Description: "网页内容采集与本地资料整理工具",
		Services: []application.Service{
			application.NewService(&GreetService{}),
			application.NewService(collectionService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// Collection tasks can now publish typed progress events to the frontend.
	collectionService.setProgressEmitter(func(event CollectionProgressEvent) {
		app.Event.Emit(CollectionProgressEventName, event)
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "WebCollector",
		Width:  1180,
		Height: 900,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(11, 16, 32),
		URL:              "/",
	})


	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
