import java.util.zip.ZipFile
import org.gradle.api.artifacts.type.ArtifactTypeDefinition.ARTIFACT_TYPE_ATTRIBUTE

plugins {
  alias(libs.plugins.kotlin.jvm)
  alias(libs.plugins.kotlin.serialization)
  alias(libs.plugins.vanniktech.publish)
  alias(libs.plugins.ktfmt)
}

group = "io.event-spec"

version = project.findProperty("releaseVersion") as? String ?: "0.1.0"

repositories {
  mavenCentral()
  // Robolectric needs parts of androidx.test, which are only there.
  google { content { includeGroupByRegex("androidx\\..*") } }
}

dependencies {
  // AndroidDevice has a Hook and an EventStore, so the api is part of its API.
  api(project(":api"))
  implementation(libs.kotlinx.coroutines.core)
  // Android's classes as of API level 26, the lowest with the java.time that the api needs. An app
  // has its own, so nothing of Android gets into the published dependencies, and no Android SDK is
  // needed to build this.
  compileOnly(libs.android.all)
  testCompileOnly(libs.android.all)
  // Robolectric's own classes name ones of later Androids. The tests run on the one they ask for.
  testRuntimeOnly(libs.android.all.latest)
  testImplementation(kotlin("test-junit"))
  testImplementation(libs.robolectric)
  testImplementation(project(":provider-event-spec"))
}

// Parts of androidx.test are only published as an .aar, an Android library. This takes the classes
// out of it for the tests.
abstract class ClassesOfAar : TransformAction<TransformParameters.None> {
  @get:InputArtifact abstract val aar: Provider<FileSystemLocation>

  override fun transform(outputs: TransformOutputs) {
    val file = aar.get().asFile
    ZipFile(file).use { zip ->
      zip.getInputStream(zip.getEntry("classes.jar")).use { classes ->
        outputs.file("${file.nameWithoutExtension}.jar").outputStream().use { classes.copyTo(it) }
      }
    }
  }
}

dependencies {
  registerTransform(ClassesOfAar::class) {
    from.attribute(ARTIFACT_TYPE_ATTRIBUTE, "aar")
    to.attribute(ARTIFACT_TYPE_ATTRIBUTE, "jar")
  }
}

configurations.testRuntimeClasspath {
  attributes { attribute(ARTIFACT_TYPE_ATTRIBUTE, "jar") }
}

// Robolectric runs the tests on Android's own code, and needs JUnit 4.
tasks.test { useJUnit() }

kotlin { jvmToolchain(17) }

mavenPublishing {
  publishToMavenCentral(automaticRelease = true)
  signAllPublications()

  coordinates("io.event-spec", "kotlin-android", version.toString())

  pom {
    name = "event-spec for Android"
    description = "Anonymous ID, sessions and an offline queue for event-spec in Android apps"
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
