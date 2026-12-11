import type { RequestHandler } from "./$types";
import type { Msg } from "nats";
import { getNatsConnection, sc } from "#lib/server/nats-client.js";
import { feedMessage, feedSubjects, mergeSources } from "#lib/server/feed.js";
import { relayToSse, sseResponse } from "#lib/server/sse.js";
import {
  forbidden,
  messageSubjectAllowed,
  subjectFilterAllowed,
} from "#lib/server/scope.js";

/**
 * SSE endpoint for the live feed. The dashboard connects as the user "observer" of the cluster
 * account, which imports each namespace's discussion, lifecycle and chat subjects as
 * from.<ns>.kubemoot.<kind>.<ns>.>. This route subscribes to the imports that carry the
 * requested filter and maps every message back to its original subject
 * (kubemoot.discuss.<ns>.<crew>.<channel>.<thread>) before it reaches the browser, so the rest of
 * the app is unchanged. A message a JetStream consumer aimed at the subscription (its reply is a
 * $JS.ACK subject) is not a live publish and is dropped. The subscriptions end when the browser
 * disconnects. Only the live feed is served; history comes through a crew's door.
 *
 * Usage: GET /api/nats/subscribe?subject=kubemoot.>
 */
export const GET: RequestHandler = async ({ url }) => {
  const subject = url.searchParams.get("subject") || "kubemoot.>";
  const imports = feedSubjects(subject);
  if (!imports) return forbidden("subject");
  if (!(await subjectFilterAllowed(subject))) return forbidden("subject");

  return sseResponse(async (sink) => {
    const nc = await getNatsConnection();
    const subs = imports.map((from) => nc.subscribe(from));
    sink.data({ type: "connected", subject });
    // The relay ends the stream itself; it is not awaited so the cleanup below is returned now.
    relayToSse(mergeSources<Msg>(subs), sink, (msg: Msg) => {
      const feed = feedMessage(msg);
      return feed && messageSubjectAllowed(feed.subject)
        ? {
            type: "message",
            subject: feed.subject,
            data: sc.decode(msg.data),
            timestamp: new Date().toISOString(),
          }
        : undefined;
    }).catch(() => undefined);
    return () => subs.forEach((sub) => sub.unsubscribe());
  });
};
