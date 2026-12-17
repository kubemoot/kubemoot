package ai.kubemoot.agent.signal;

/** The panel kinds as the operator hands them to an agent, for the signal tests. */
public final class SignalTestKinds {

    /** KUBEMOOT_DISCUSS_SIGNALS for panel: every kind the runtime has logic for. */
    public static final String PANEL = """
            [{"name":"agree","meaning":"your finding stands","terminal":true,"addressed":false},
             {"name":"concern","meaning":"a finding is wrong or unverified","terminal":true,"addressed":false},
             {"name":"question","meaning":"ask the agent that made a finding to recheck it","terminal":false,"addressed":true},
             {"name":"stand_aside","meaning":"nothing to add","terminal":true,"addressed":false},
             {"name":"tool_gap","meaning":"a tool is missing","terminal":true,"addressed":false},
             {"name":"no_data","meaning":"the tools returned nothing usable","terminal":true,"addressed":false},
             {"name":"block","meaning":"a finding contradicts your results","terminal":true,"addressed":false}]""";

    /** the panel archetype as shipped: a concern names the agent it doubts and starts that agent's recheck. */
    public static final String PANEL_CONCERN_RECHECK = PANEL.replace(
            "{\"name\":\"concern\",\"meaning\":\"a finding is wrong or unverified\",\"terminal\":true,\"addressed\":false}",
            "{\"name\":\"concern\",\"meaning\":\"a finding is wrong or unverified\",\"terminal\":true,"
                    + "\"addressed\":true,\"startsRecheck\":true}");

    private SignalTestKinds() {
    }

    /** The panel kinds with the addressed concern, parsed. */
    public static DeclaredSignals panelConcernRecheck() {
        return DeclaredSignals.parse(PANEL_CONCERN_RECHECK);
    }

    /** The panel kinds, parsed. */
    public static DeclaredSignals panel() {
        return DeclaredSignals.parse(PANEL);
    }
}
