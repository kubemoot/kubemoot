/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package ompi

import (
	"github.com/kubemoot/kubemoot/operator/pkg/crewmemory"
	"github.com/kubemoot/kubemoot/operator/pkg/crewscope"
)

// ExportFiles is the export of one scope before it is written anywhere: map the facts the store
// exported to memory objects and render every document, checked against the schema. The returned
// Export names the entries that were left out; the files map is relative path to content (see Files).
func ExportFiles(
	res crewmemory.ReadResult, scope crewscope.Scope, withMarkdown bool, opts Options,
) (Export, map[string][]byte, error) {
	exp, err := Build(scope, res, opts)
	if err != nil {
		return Export{}, nil, err
	}
	files, err := Files(exp, withMarkdown)
	if err != nil {
		return Export{}, nil, err
	}
	return exp, files, nil
}
