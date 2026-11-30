// Test tiers for the Gradle builds: every project applies this after its plugins with
//   apply(from = "../config/gradle/test-tiers.gradle.kts")
//
//   test         short tests only: no class tagged medium or long. Runs on every pull request
//                and every push to main, so it stays under a few seconds per class.
//   mediumTest   classes tagged @Tag("medium"): a few seconds to about a minute (a Spring
//                context, a real clock, a local server).
//   longTest     classes tagged @Tag("long"): over a minute, or needing real infrastructure.
// mediumTest and longTest run in the pre-release Staging workflow. Tag a new slow test class
// with org.junit.jupiter.api.Tag; docs/community/development.md describes the tiers.
// The shared Test configuration (JUnit platform, system properties) comes from each build's
// own tasks.withType<Test> block, which configures these tasks as well.

val tiers = listOf("medium", "long")

tasks.named<Test>("test") {
    useJUnitPlatform {
        excludeTags(*tiers.toTypedArray())
    }
}

val testSources = the<SourceSetContainer>()["test"]

tiers.forEach { tier ->
    tasks.register<Test>("${tier}Test") {
        description = "Runs the tests tagged $tier."
        group = "verification"
        testClassesDirs = testSources.output.classesDirs
        classpath = testSources.runtimeClasspath
        useJUnitPlatform {
            includeTags(tier)
        }
        shouldRunAfter(tasks.named("test"))
    }
}

// One coverage report across every tier that ran.
tasks.withType<JacocoReport>().configureEach {
    mustRunAfter(tasks.withType<Test>())
    executionData.setFrom(
        tasks.withType<Test>().map { it.extensions.getByType<JacocoTaskExtension>().destinationFile }
    )
}
