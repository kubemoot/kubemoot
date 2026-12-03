package ai.kubemoot.agent.rag;

import java.sql.Connection;
import java.sql.DriverManager;

/** A runtime that searches a vector table itself instead of calling the contract's tool. */
class DirectSearch {
    Connection open(String url) throws Exception {
        return DriverManager.getConnection(url);
    }
}
