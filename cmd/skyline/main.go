package main

import (
	"os"

	"skyline-windows/internal/brain"
	"skyline-windows/internal/config"
	"skyline-windows/internal/tools"
	"skyline-windows/internal/wingui"
	"skyline-windows/internal/winplatform"
)

func main() {
	store, err := config.NewStore("")
	if err != nil {
		os.Exit(1)
	}

	plat := winplatform.NewPlatform()
	plat.Init()
	defer plat.Shutdown()

	home, _ := os.UserHomeDir()
	tb := tools.NewToolbox(home, plat)
	skills := brain.NewSkillShelf(store.SkillsDir())

	ctrl := wingui.NewController(store, plat, tb, skills)
	wingui.RunNativeApp(ctrl)
}
