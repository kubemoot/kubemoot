package ai.kubemoot.placement;

class Conn {
    Object build(NatsConnectionSettings s) {
        return s.configure(builder()).credentialPath("/creds").build();
    }
}
