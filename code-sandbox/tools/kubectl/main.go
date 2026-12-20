// Command kubectl is the upstream kubectl command tree (k8s.io/kubectl) as a static binary,
// pinned by this module's go.sum. The reader mode of code-sandbox puts it on the program's PATH.
package main

import (
	"os"

	"k8s.io/component-base/cli"
	"k8s.io/kubectl/pkg/cmd"
)

func main() {
	os.Exit(cli.Run(cmd.NewDefaultKubectlCommand()))
}
