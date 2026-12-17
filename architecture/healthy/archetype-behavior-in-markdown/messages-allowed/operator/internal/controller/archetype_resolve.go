package controller

import "fmt"

const labelArchetype = "kubemoot.ai/archetype"

func archetypeFileNames() []string {
	return []string{"participation.md"}
}

func notInstalled(name string) string {
	return fmt.Sprintf("archetype %q is not installed, so no archetype files reach the agents", name)
}

func roleUnknown(name, role string) string {
	return fmt.Sprintf("CrewArchetype %q declares no role %q, so the agent takes only the files that name no role", name, role)
}

const envDefaultCrewArchetype = "KUBEMOOT_DEFAULT_CREW_ARCHETYPE"
const reasonArchetypeDefaulted = "ArchetypeDefaulted"
