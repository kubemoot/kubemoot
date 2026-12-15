plugins {
    java
    jacoco
    checkstyle
    id("org.springframework.boot") version "4.2.0"
    id("io.spring.dependency-management") version "1.1.7"
}

group = "kubemoot.ai"
version = "0.1.0-SNAPSHOT"
description = "Kubemoot MCP Gateway - MCP aggregation gateway on the official MCP Java SDK"

java {
    toolchain {
        languageVersion = JavaLanguageVersion.of(25)
    }
}


// The repository's shared complexity ruleset (config/checkstyle/checkstyle.xml) runs
// over main and test sources as part of `check`; any finding fails the build.
checkstyle {
    toolVersion = "14.3.0"
    configFile = rootDir.resolve("../config/checkstyle/checkstyle.xml")
    maxWarnings = 0
    isIgnoreFailures = false
}

repositories {
    mavenCentral()
}

dependencies {
    // Spring Boot
    implementation("org.springframework.boot:spring-boot-starter-web")
    implementation("org.springframework.boot:spring-boot-starter-webflux")
    implementation("org.springframework.boot:spring-boot-starter-actuator")

    // Jackson for JSON serialization
    implementation("com.fasterxml.jackson.core:jackson-databind")
    implementation("com.fasterxml.jackson.datatype:jackson-datatype-jsr310")

    // The official MCP Java SDK (MIT, the MCP project's own SDK): the gateway speaks MCP only
    // through it, as a client to the MCP servers and as a server to agentgateway and the operator
    // (Streamable HTTP, and SSE while anything still uses it). The same major line and exact
    // version as the agent-runtime; Renovate updates both. mcp-core with the Jackson 2 binding,
    // not the `mcp` bundle, which brings Jackson 3 beside the one the gateway already carries.
    implementation("io.modelcontextprotocol.sdk:mcp-core:2.2.1")
    implementation("io.modelcontextprotocol.sdk:mcp-json-jackson2:2.2.1")
    // The SDK's Spring transports (from Spring AI, MIT-compatible Apache-2.0, built on mcp-core): the
    // client over WebClient, so the gateway's connection pool, redirect refusal and reply limit still
    // apply, and the server over Spring MVC, which the gateway already runs.
    implementation("org.springframework.ai:mcp-spring-webflux:2.1.0")
    implementation("org.springframework.ai:mcp-spring-webmvc:2.1.0")

    // RE2 regular expressions for tool argument rules: linear-time matching and the same
    // dialect the operator validates (BSD-3-Clause, pure Java). Pinned to an exact version.
    implementation("com.google.re2j:re2j:1.9")

    // Testing
    testImplementation("org.springframework.boot:spring-boot-starter-test")
    testImplementation("io.projectreactor:reactor-test")
    testRuntimeOnly("org.junit.platform:junit-platform-launcher")
}

tasks.withType<Test> {
    useJUnitPlatform()
}

apply(from = "../config/gradle/test-tiers.gradle.kts")

tasks.jacocoTestReport {
    reports {
        xml.required.set(true)
    }
}

tasks.test {
    finalizedBy(tasks.jacocoTestReport)
}

