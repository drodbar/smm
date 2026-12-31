package main

import (
	"flag"
	"fmt"
	"os"
	"smm/internal/bootstrap"
	"smm/internal/config"
	"smm/internal/model"
	"smm/internal/provider"

	tea "charm.land/bubbletea/v2"
)

var version = "dev"

func init() {
	bootstrap.LoadConfig()
	bootstrap.SetLog()
}

func main() {
	projectIdFlag := flag.String("p", "", "Project ID to use, or \"ID TYPE [SETTINGS]\" to add a project")
	versionFlag := flag.Bool("v", false, "Show version and exit")
	flag.Parse()

	if *versionFlag {
		fmt.Println(version)
		os.Exit(0)
	}

	projectId := config.GetSelectedProjectId()
	if *projectIdFlag != "" {
		id, added, err := provider.Resolve(*projectIdFlag)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if added {
			if err := config.Save(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		projectId = id
	}

	m := model.New(projectId)
	defer m.Close()

	_, err := tea.NewProgram(m).Run()
	if err != nil {
		return
	}
}
