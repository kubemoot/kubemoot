package ai.kubemoot.placement;

@Path("/placement/v1")
public class PlacementResource {

    @POST
    @Path("/place")
    public Response place(JsonNode body) {
        return Response.ok().build();
    }

    @GET
    @Path("/capacity")
    public Response capacity() {
        return Response.ok().build();
    }

    @POST
    @Path("/capacity/await")
    public Response awaitCapacity(JsonNode body) {
        return Response.ok().build();
    }

    @POST
    @Path("/waits")
    public Response waits(JsonNode body) {
        return Response.noContent().build();
    }

    @POST
    @Path("/threads/{threadId}/plan")
    public Response plan(@PathParam("threadId") String threadId, JsonNode body) {
        return Response.accepted().build();
    }

    @POST
    @Path("/drain")
    public Response drain(JsonNode body) {
        return Response.noContent().build();
    }
}
