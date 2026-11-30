// The entry point the Paketo Node Start buildpack finds (server.js). It starts the SvelteKit
// adapter-node server that `npm run build` writes to build/, and it makes the buildpacks keep
// the node runtime in the image the container runs from.
import './build/index.js';
