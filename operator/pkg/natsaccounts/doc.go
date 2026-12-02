/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package natsaccounts mints the decentralized-authentication certificates of the bus: the
// operator trust, one account per namespace, and one short-lived user per component. It is glue
// over NATS's own libraries (nats-io/jwt and nkeys) and holds no policy of its own: which subjects
// a component may use is pkg/mesh's, which accounts exist is the operator's.
//
// The model. The NATS server trusts one operator key and receives the accounts the Kubemoot
// operator signs. A namespace's crews share one account, a separate subject space and a separate
// JetStream namespace, so the wall between namespaces is the server's. Inside an account each
// component holds a user limited to its own crew's assets. The operator never talks to the server
// on a component's behalf: a component connects with its certificate, and the server never calls
// Kubemoot, so a Kubemoot outage leaves every issued credential working until it expires.
package natsaccounts
