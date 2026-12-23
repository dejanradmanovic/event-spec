plugins {
  alias(libs.plugins.kotlin.jvm)
  alias(libs.plugins.vanniktech.publish)
  alias(libs.plugins.ktfmt)
}

group = "io.event-spec"

version = project.findProperty("releaseVersion") as? String ?: "0.1.0"

repositories { mavenCentral() }

dependencies {
  // LoggingHook extends the api's Hook and takes an SLF4J Logger, so both are part of its API.
  api(project(":api"))
  api(libs.slf4j.api)
  testImplementation(kotlin("test"))
  testImplementation(libs.kotlinx.coroutines.test)
  testImplementation(libs.logback.classic)
}

tasks.test { useJUnitPlatform() }

kotlin { jvmToolchain(17) }

mavenPublishing {
  publishToMavenCentral(automaticRelease = true)
  signAllPublications()

  coordinates("io.event-spec", "kotlin-hooks-logging", version.toString())

  pom {
    name = "event-spec Kotlin Logging Hook"
    description =
        "Structured logging hook for event-spec: one SLF4J line per analytics call and per provider outcome, joined by a trace ID"
    url = "https://event-spec.io"
    licenses {
      license {
        name = "Apache-2.0"
        url = "https://www.apache.org/licenses/LICENSE-2.0"
      }
    }
    developers {
      developer {
        id = "dejanradmanovic"
        name = "Dejan Radmanovic"
        email = "dejan.radmanovic@vicert.com"
      }
    }
    scm {
      connection = "scm:git:git://github.com/dejanradmanovic/event-spec.git"
      developerConnection = "scm:git:ssh://github.com/dejanradmanovic/event-spec.git"
      url = "https://github.com/dejanradmanovic/event-spec"
    }
  }
}
