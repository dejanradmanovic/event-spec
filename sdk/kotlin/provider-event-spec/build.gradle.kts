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
  // Request bodies the Go provider sends for the inputs in WireParityTest.
  val wireBodies = rootProject.file("../../provider/event-spec/testdata/wire_bodies.json")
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

  coordinates("io.event-spec", "kotlin-provider-event-spec", version.toString())

  pom {
    name = "event-spec Kotlin Server Provider"
    description =
        "Thin-client analytics provider for event-spec — forwards events to the event-spec runtime ingestion server over HTTP"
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
