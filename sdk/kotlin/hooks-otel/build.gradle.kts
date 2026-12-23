plugins {
  alias(libs.plugins.kotlin.jvm)
  alias(libs.plugins.vanniktech.publish)
  alias(libs.plugins.ktfmt)
}

group = "io.event-spec"

version = project.findProperty("releaseVersion") as? String ?: "0.1.0"

repositories { mavenCentral() }

dependencies {
  // OtelHook extends the api's Hook and takes an OpenTelemetry TracerProvider, so both are part
  // of its API. The hook never depends on an OpenTelemetry SDK: the application brings one.
  api(project(":api"))
  api(libs.opentelemetry.api)
  // Carries the OpenTelemetry context across the coroutines a call runs in.
  implementation(libs.opentelemetry.extension.kotlin)
  implementation(libs.kotlinx.coroutines.core)
  testImplementation(kotlin("test"))
  testImplementation(libs.kotlinx.coroutines.test)
  testImplementation(libs.opentelemetry.sdk.testing)
  testImplementation(project(":provider-event-spec"))
}

tasks.test { useJUnitPlatform() }

kotlin { jvmToolchain(17) }

mavenPublishing {
  publishToMavenCentral(automaticRelease = true)
  signAllPublications()

  coordinates("io.event-spec", "kotlin-hooks-otel", version.toString())

  pom {
    name = "event-spec Kotlin OpenTelemetry Hook"
    description =
        "OpenTelemetry hook for event-spec: a span per analytics call and per provider, and the trace context on provider requests"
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
