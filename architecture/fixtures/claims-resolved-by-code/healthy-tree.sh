#!/usr/bin/env bash
# A minimal healthy tree for claims-resolved-by-code: the six files the rule reads, each as small as it can be and keep the rule's
# anchors, and the test names it requires. A violation fixture builds this tree, then breaks one thing. Usage: healthy-tree.sh <root>
set -euo pipefail
root="$1"
nats="${root}/agent-runtime/src/main/java/ai/kubemoot/agent/nats"
tests="${root}/agent-runtime/src/test/java/ai/kubemoot/agent/nats"
mkdir -p "${nats}" "${tests}" "${root}/operator/internal/controller" "${root}/agent-sidecar/internal/bus"
cat > "${nats}/SourcedClaims.java" <<'JAVA'
package ai.kubemoot.agent.nats;

final class SourcedClaims {
    static final String UNSUPPORTED = "UNSUPPORTED";

    static String read(String agent, java.util.List<String> refs, Sources sources) {
        for (String ref : refs) {
            if (!sources.producedKey(agent, ref) && !sources.givenLabel(agent, ref)) {
                return UNSUPPORTED;
            }
        }
        return "SUPPORTED";
    }

    interface Sources {
        boolean producedKey(String agent, String ref);
        boolean givenLabel(String agent, String ref);
    }
}
JAVA
cat > "${nats}/ClaimsReading.java" <<'JAVA'
package ai.kubemoot.agent.nats;

final class ClaimsReading {
    private static String claimsNote() {
        return "note";
    }
    private final boolean on;

    ClaimsReading(boolean on) {
        this.on = on;
    }

    String promptNote() {
        return on ? claimsNote() : "";
    }

    Object of(String threadId) {
        if (!on) {
            return null;
        }
        return SourcedClaims.read("a", java.util.List.of(), null);
    }
}
JAVA
cat > "${nats}/ClaimsWiring.java" <<'JAVA'
package ai.kubemoot.agent.nats;

final class ClaimsWiring {
    ClaimsReading reading() {
        return ClaimsReading.fromConfig(null, null, null);
    }
}
JAVA
for f in DiscussionOrchestrator DiscussionSubscriber; do
cat > "${nats}/${f}.java" <<JAVA
package ai.kubemoot.agent.nats;

final class ${f} {
    String formatThread() {
        var claimsOfThread = claimsWiring.reading().of("t");
        return claimsOfThread.read(msg.agentName, msg.content, msg.evidence);
    }
}
JAVA
done
cat > "${root}/operator/internal/controller/agent_controller.go" <<'GO'
package controller

func claimsSourcedEnv(crew *Crew) []EnvVar {
	if crew == nil || crew.Spec.Claims == nil || !crew.Spec.Claims.Sourced {
		return nil
	}
	return []EnvVar{{Name: "KUBEMOOT_CLAIMS_SOURCED", Value: "true"}}
}
GO
cat > "${root}/agent-sidecar/internal/bus/turnrun.go" <<'GO'
package bus

func annotate(md map[string]any, out Outcome, claimsSourced bool) {
	evidence := out.Evidence
	if !claimsSourced {
		evidence = a2a.WithoutClaims(evidence)
	}
	md["evidence"] = evidence
}
GO
{
  echo "package ai.kubemoot.agent.nats;"
  echo "class ClaimsTests {"
  for t in aClaimWhoseRefIsAKeyTheAgentProducedIsSupported anUnknownKeyIsUnsupportedAndStaysVisible anotherAgentsKeyDoesNotBackThisAgentsClaim \
    claimsAreNeverDroppedEvenPastTheCap withTheSwitchOffTheSynthesisReadsTheThreadExactlyAsBeforeClaimsExisted \
    claimsOff_aReviewReadsTheThreadExactlyAsBeforeClaimsExisted; do
    echo "    void ${t}() {}"
  done
  echo "}"
} > "${tests}/ClaimsTest.java"
