plugins {
    java
    jacoco
    checkstyle
    id("org.springframework.boot") version "4.2.0"
    id("io.spring.dependency-management") version "1.1.7"
}

group = "kubemoot.ai"
version = "0.1.0-SNAPSHOT"
description = "Kubemoot MCP Gateway - Spring AI based MCP aggregation gateway"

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

dependencyManagement {
    imports {
        mavenBom("org.springframework.ai:spring-ai-bom:2.1.0")
    }
}

dependencies {
    // Spring Boot
    implementation("org.springframework.boot:spring-boot-starter-web")
    implementation("org.springframework.boot:spring-boot-starter-webflux")
    implementation("org.springframework.boot:spring-boot-starter-actuator")

    // Jackson for JSON serialization
    implementation("com.fasterxml.jackson.core:jackson-databind")
    implementation("com.fasterxml.jackson.datatype:jackson-datatype-jsr310")

    // Spring AI MCP support
    implementation("org.springframework.ai:spring-ai-mcp")

    // RE2 regular expressions for tool argument rules: linear-time matching and the same
    // dialect the operator validates (BSD-3-Clause, pure Java). Pinned to an exact version.
    implementation("com.google.re2j:re2j:1.8")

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

