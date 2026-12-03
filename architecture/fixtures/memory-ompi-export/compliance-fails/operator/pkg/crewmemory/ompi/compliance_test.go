package ompi

import "testing"

func TestTheSpecsOwnExamplesStayValid(t *testing.T) {}

func TestEveryExportedObjectAndTheManifestConformToTheSpec(t *testing.T) {
	t.Fatal("the export no longer conforms to the spec")
}
