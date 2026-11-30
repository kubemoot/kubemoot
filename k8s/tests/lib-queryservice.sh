#!/usr/bin/env bash
# Helpers for the query service engine: which engine the cluster runs and the names and endpoint
# each engine gives a RAGSource. Sourced by test-ragsource-queryservice.sh, tested by lib.test.sh.
# The engine is spec.queryService.engine of the default KubemootConfig; empty or any value but
# python means go, as in the operator.

# query_service_engine prints go or python.
query_service_engine() {
    local engine
    engine=$(kubectl get kubemootconfig default -o jsonpath='{.spec.queryService.engine}' 2>/dev/null) || engine=""
    if [ "$engine" = "python" ]; then
        echo python
    else
        echo go
    fi
}

# query_service_workload prints the name of the Deployment and Service that serve a RAGSource:
# one per namespace under go, one per RAGSource under python. Args: engine ragsource namespace
query_service_workload() {
    if [ "$1" = "python" ]; then
        echo "${2}-query"
    else
        echo "${3}-query"
    fi
}

# query_endpoint_ok succeeds when a RAGSource's status.queryEndpoint has the shape its engine
# gives it: http://<workload>.<namespace>:<port> under python, the same with /sources/<ragsource>
# under go. Args: engine ragsource namespace endpoint
query_endpoint_ok() {
    local engine="$1" rag="$2" ns="$3" endpoint="$4" workload
    workload=$(query_service_workload "$engine" "$rag" "$ns")
    if [ "$engine" = "python" ]; then
        [[ "$endpoint" == "http://${workload}.${ns}:"* && "$endpoint" != *"/sources/"* ]]
    else
        [ "$endpoint" = "http://${workload}.${ns}:8000/sources/${rag}" ]
    fi
}
