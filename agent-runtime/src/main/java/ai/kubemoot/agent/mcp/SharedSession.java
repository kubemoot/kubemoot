package ai.kubemoot.agent.mcp;

import java.util.function.Consumer;
import java.util.function.Supplier;

/**
 * One session that several calls use at once. A call that fails retires the session it used: later calls
 * open a new one, and the retired one is closed when the last call still on it has ended, so a failure
 * never fails the calls beside it. A failure reported for a session already replaced changes nothing.
 */
final class SharedSession<C> {

    private final Supplier<C> open;
    private final Consumer<C> close;
    private Holder<C> current;

    SharedSession(Supplier<C> open, Consumer<C> close) {
        this.open = open;
        this.close = close;
    }

    /** The current session, opened when there is none, held until the lease is closed. */
    synchronized Lease acquire() {
        if (current == null) {
            current = new Holder<>(open.get());
        }
        current.users++;
        return new Lease(current);
    }

    private synchronized void retire(Holder<C> holder) {
        holder.retired = true;
        if (current == holder) {
            current = null;
        }
    }

    private void release(Holder<C> holder) {
        boolean last;
        synchronized (this) {
            last = --holder.users == 0 && holder.retired;
        }
        if (last) {
            close.accept(holder.session);
        }
    }

    private static final class Holder<C> {
        private final C session;
        private int users;
        private boolean retired;

        private Holder(C session) {
            this.session = session;
        }
    }

    /** One call's hold on the session. */
    final class Lease implements AutoCloseable {
        private final Holder<C> holder;

        private Lease(Holder<C> holder) {
            this.holder = holder;
        }

        C session() {
            return holder.session;
        }

        /** The call failed for a reason that is not the server's answer. */
        void failed() {
            retire(holder);
        }

        @Override
        public void close() {
            release(holder);
        }
    }
}
