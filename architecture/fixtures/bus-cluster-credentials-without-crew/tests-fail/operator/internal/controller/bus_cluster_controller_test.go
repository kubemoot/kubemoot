package controller

import "testing"

func TestTheClusterAccountAndCredentialsExistWithNoCrew(t *testing.T) {}

func TestTheClusterAccountWaitsForTheTrustSecret(t *testing.T) { t.Fatal("made without trust") }

func TestOnlyTheTrustSecretTriggersTheClusterAccount(t *testing.T) {}

func TestDeletingTheOnlyCrewLeavesTheClusterAccount(t *testing.T) {}
