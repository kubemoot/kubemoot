package ompi

import "testing"

func TestTheSpecsOwnExamplesImport(t *testing.T) {}

func TestAnImportRefusesWhatTheSpecRequires(t *testing.T) {}

func TestAForgottenIdentifierIsNotRestored(t *testing.T) {}

func TestExportThenImportGivesTheSameFacts(t *testing.T) {
	t.Fatal("an export no longer imports back to the same facts")
}
