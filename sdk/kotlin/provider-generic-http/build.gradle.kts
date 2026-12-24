plugins {
  alias(libs.plugins.kotlin.jvm)
  alias(libs.plugins.kotlin.serialization)
  alias(libs.plugins.vanniktech.publish)
  alias(libs.plugins.ktfmt)
}

group = "io.event-spec"

version = project.findProperty("releaseVersion") as? String ?: "0.1.0"

repositories { mavenCentral() }

dependencies {
  implementation(project(":api"))
  implementation(libs.kotlinx.coroutines.core)
  implementation(libs.kotlinx.serialization.json)
  testImplementation(kotlin("test"))
  testImplementation(libs.kotlinx.coroutines.test)
  testImplementation(project(":api"))
}

tasks.test {
  useJUnitPlatform()
  // Requests the Go provider sends for the inputs in WireParityTest.
  val wireBodies = rootProject.file("../../provider/generic-http/testdata/wire_bodies.json")
  inputs.file(wireBodies)
  systemProperty("eventspec.wireBodies", wireBodies.absolutePath)
}

kotlin {
  jvmToolchain(17)
  compilerOptions { optIn.add("io.eventspec.analytics.InternalEventSpecApi") }
}

mavenPublishing {
  publishToMavenCentral(automaticRelease = true)
  signAllPublications()

  coordinates("io.event-spec", "kotlin-provider-generic-http", version.toString())

  pom {
    name = "event-spec Kotlin Generic HTTP Provider"
    description =
        "Generic HTTP provider for event-spec — sends analytics calls as JSON to endpoints you configure, with batching, retries and OAuth 2.0 tokens"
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
