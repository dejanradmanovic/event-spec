import org.jetbrains.intellij.platform.gradle.IntelliJPlatformType
import org.jetbrains.intellij.platform.gradle.TestFrameworkType
import org.jetbrains.kotlin.gradle.dsl.JvmDefaultMode
import org.jetbrains.kotlin.gradle.dsl.KotlinVersion

plugins {
  id("org.jetbrains.kotlin.jvm") version "2.5.0"
  id("org.jetbrains.intellij.platform") version "2.20.1"
  id("com.ncorti.ktfmt.gradle") version "0.29.0"
}

group = "io.event-spec"

repositories {
  mavenCentral()
  intellijPlatform { defaultRepositories() }
}

kotlin {
  jvmToolchain(21)
  // The IDE brings its own Kotlin runtime: compile against the oldest one the plugin supports.
  compilerOptions {
    apiVersion.set(KotlinVersion.KOTLIN_2_2)
    languageVersion.set(KotlinVersion.KOTLIN_2_2)
    // Interface defaults stay the platform's: no bridges in the plugin's classes.
    jvmDefault.set(JvmDefaultMode.NO_COMPATIBILITY)
  }
}

dependencies {
  intellijPlatform {
    intellijIdea("2025.3")
    plugin("com.redhat.devtools.lsp4ij:0.31.1")
    bundledPlugin("org.jetbrains.plugins.yaml")
    testFramework(TestFrameworkType.Platform)
  }
  testImplementation("junit:junit:4.13.2")
}

intellijPlatform {
  pluginConfiguration {
    ideaVersion { sinceBuild = "253" }
    changeNotes =
        "<p>The plugin is released with event-spec and has its version. What changed in each release is in the " +
            "<a href=\"https://event-spec.io/docs/changelog\">event-spec changelog</a>.</p>"
  }
  // Only a release has these: signPlugin does nothing without them.
  signing {
    certificateChain = providers.environmentVariable("JETBRAINS_CERTIFICATE_CHAIN")
    privateKey = providers.environmentVariable("JETBRAINS_PRIVATE_KEY")
  }
  // The oldest IDE the plugin supports, and the latest.
  pluginVerification {
    ides {
      create(IntelliJPlatformType.IntellijIdea, "2025.3")
      create(IntelliJPlatformType.IntellijIdea, "2026.3.2")
    }
  }
}

// The check looks for the signed zip, and passes when there is none.
tasks.verifyPluginSignature { dependsOn(tasks.signPlugin) }
