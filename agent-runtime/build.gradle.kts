plugins {
    java
    jacoco
    checkstyle
    id("io.quarkus")
}

group = "ai.kubemoot"
version = "0.1.0-SNAPSHOT"
description = "Kubemoot Agent Runtime - LangChain4j based agent execution environment"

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

val quarkusPlatformGroupId = "io.quarkus.platform"
val quarkusPlatformArtifactId = "quarkus-bom"
val quarkusPlatformVersion: String by project

dependencies {
    // Quarkus BOM
    implementation(enforcedPlatform("${quarkusPlatformGroupId}:${quarkusPlatformArtifactId}:${quarkusPlatformVersion}"))
    // quarkus-langchain4j BOM from the same Quarkus platform release, so the
    // extension and the langchain4j core it resolves match the Quarkus version
    implementation(enforcedPlatform("${quarkusPlatformGroupId}:quarkus-langchain4j-bom:${quarkusPlatformVersion}"))

    // Quarkus core
    implementation("io.quarkus:quarkus-arc")
    implementation("io.quarkus:quarkus-rest")
    implementation("io.quarkus:quarkus-rest-jackson")

    // Jackson for JSON serialization
    implementation("com.fasterxml.jackson.core:jackson-databind")
    implementation("com.fasterxml.jackson.datatype:jackson-datatype-jsr310")
    // ResultType tells a YAML result from plain text by parsing it, as workspace-access does. SnakeYAML
    // is already on the classpath (Quarkus config); it is read with SafeConstructor, which builds only
    // maps, lists and scalars, so the native image needs no reflection for it.
    implementation("org.yaml:snakeyaml")

    // The JDK HTTP client for the chat models ChatModelPool builds per endpoint. The
    // Quarkus extension wires its own client only into the model it injects, so a model
    // built by hand finds no HTTP client through ServiceLoader in the native image;
    // ChatModelPool sets this one explicitly (java.net.http, native-safe).
    implementation("dev.langchain4j:langchain4j-http-client-jdk")
    // The OpenAI-compatible chat client every agent call goes through, whatever the
    // engine (Ollama, vLLM, SGLang, a hosted API): the plain library, not the Quarkus
    // extension, because ChatModelPool builds one model per endpoint itself.
    implementation("dev.langchain4j:langchain4j-open-ai")
    // ToolExecutor and the other tool types, which no Quarkus extension brings in.
    implementation("dev.langchain4j:langchain4j")

    // MCP protocol client (framework-agnostic, used for direct MCP server connections).
    // mcp-core with the Jackson 2 binding instead of the `mcp` bundle, which brings
    // Jackson 3 and a YAML stack: the agent keeps the one Jackson that Quarkus manages
    // and the native image carries no second JSON library.
    implementation("io.modelcontextprotocol.sdk:mcp-core:2.2.1")
    implementation("io.modelcontextprotocol.sdk:mcp-json-jackson2:2.2.1")

    // Placement: tickets, server selection and placement policies, shared with the placement
    // service. Its CDI beans are indexed through quarkus.index-dependency in application.properties.
    implementation("ai.kubemoot:placement-core")

    // NATS - publish chat events to NATS JetStream
    implementation("io.nats:jnats:2.27.0")

    // Observability
    implementation("io.quarkus:quarkus-micrometer-registry-prometheus")
    implementation("io.quarkus:quarkus-smallrye-health")
    // OpenTelemetry traces, exported over OTLP only when an endpoint is set; see tracing/.
    implementation("io.quarkus:quarkus-opentelemetry")
    testImplementation("io.opentelemetry:opentelemetry-sdk-testing")

    // REST client for RAG and Gateway
    implementation("io.quarkus:quarkus-rest-client-jackson")

    // SSE support
    implementation("io.quarkus:quarkus-rest-qute")

    // No container-image extension. CI compiles the native binary on the runner, then
    // Paketo buildpacks package it unchanged: the Procfile buildpack runs it as the web
    // process (src/main/buildpacks/Procfile) on the pinned ubuntu-noble-run-tiny run image,
    // in an in-cluster build pod (.github/workflows/ci-agent-runtime.yaml).

    // Testing
    testImplementation(testFixtures("ai.kubemoot:placement-core"))
    testImplementation("io.quarkus:quarkus-junit5")
    testImplementation("io.rest-assured:rest-assured")
    testImplementation("org.mockito:mockito-core")
    testImplementation("org.awaitility:awaitility")
    // Validates what the runtime writes on the bus against operator/pkg/bus/schema.
    testImplementation("com.networknt:json-schema-validator:3.0.9")
}

tasks.withType<Test> {
    useJUnitPlatform()
    systemProperty("java.util.logging.manager", "org.jboss.logmanager.LogManager")
}

apply(from = "../config/gradle/test-tiers.gradle.kts")

tasks.jacocoTestReport {
    reports {
        xml.required.set(true)
    }
}

// The tests read the base prompt files the operator chart ships, as the operator writes them to
// an agent's policy directory: the same files with their frontmatter removed.
val basePromptDir = layout.projectDirectory.dir("../operator/chart/kubemoot-operator/prompts/kubemoot")
val promptFixtures = layout.buildDirectory.dir("prompt-fixtures")
val prepareBasePrompts by tasks.registering {
    inputs.dir(basePromptDir)
    outputs.dir(promptFixtures)
    doLast {
        val out = promptFixtures.get().asFile
        out.deleteRecursively()
        out.mkdirs()
        basePromptDir.asFile.listFiles()!!.forEach { f ->
            val text = f.readText()
            val body = if (text.startsWith("---\n")) text.substringAfter("\n---\n").trimStart('\n') else text
            File(out, f.name).writeText(body)
        }
    }
}

// Every test tier reads them: the short tier (test) and the tiers test-tiers.gradle.kts registers.
tasks.withType<Test> {
    dependsOn(prepareBasePrompts)
    systemProperty("agent.prompt-files-dir", promptFixtures.get().asFile.absolutePath)
}

tasks.test {
    finalizedBy(tasks.jacocoTestReport)
}

tasks.withType<JavaCompile> {
    options.encoding = "UTF-8"
    options.compilerArgs.add("-parameters")
}
