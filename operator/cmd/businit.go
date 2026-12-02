/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/pkg/natsaccounts"
)

// busInitMarker separates the two documents bus-init prints.
const busInitMarker = "# ---- nats-values ----"

// runBusInit is the "bus-init" subcommand. It makes the trust of an install: the operator key and the
// system account key, as a Secret for the Kubemoot operator, and the public half as values for the
// NATS chart, which the server needs before it starts and the operator is not yet running to give.
// It prints both to out, the Secret first and then the values after a marker line, and writes nothing
// else: the person (or the quickstart) applies the Secret and gives the values to helm. Run it once;
// to print the values of an existing install again, give it the Secret's seeds.
func runBusInit(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("bus-init", flag.ContinueOnError)
	ns := fs.String("namespace", "kubemoot", "the namespace of the Kubemoot operator, where the Secret lives")
	opSeed := fs.String("operator-seed-file", "", "reuse this operator seed instead of making one")
	sysSeed := fs.String("system-seed-file", "", "reuse this system account seed instead of making one")
	if err := fs.Parse(args); err != nil {
		return err
	}
	trust, err := loadOrMakeTrust(*opSeed, *sysSeed)
	if err != nil {
		return err
	}
	auth, err := natsaccounts.NewAuthority(trust)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, `apiVersion: v1
kind: Secret
metadata:
  name: %s
  namespace: %s
  labels:
    app.kubernetes.io/managed-by: kubemoot-bus-init
type: Opaque
stringData:
  %s: %s
  %s: %s
%s
%s`, busacct.TrustSecret, *ns, busacct.TrustOperatorKey, trust.OperatorSeed, busacct.TrustSystemKey,
		trust.SystemAccountSeed, busInitMarker, auth.Bundle().ChartValues())
	return err
}

func loadOrMakeTrust(opFile, sysFile string) (natsaccounts.Trust, error) {
	if (opFile == "") != (sysFile == "") {
		return natsaccounts.Trust{}, fmt.Errorf("give both --operator-seed-file and --system-seed-file, or neither")
	}
	if opFile == "" {
		return natsaccounts.NewTrust()
	}
	op, err := os.ReadFile(opFile)
	if err != nil {
		return natsaccounts.Trust{}, err
	}
	sys, err := os.ReadFile(sysFile)
	if err != nil {
		return natsaccounts.Trust{}, err
	}
	return natsaccounts.Trust{OperatorSeed: []byte(strings.TrimSpace(string(op))),
		SystemAccountSeed: []byte(strings.TrimSpace(string(sys)))}, nil
}
