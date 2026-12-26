import org.jetbrains.intellij.platform.gradle.IntelliJPlatformType
import org.jetbrains.intellij.platform.gradle.TestFrameworkType
import org.jetbrains.kotlin.gradle.dsl.JvmDefaultMode
import org.jetbrains.kotlin.gradle.dsl.KotlinVersion

plugins {
  id("org.jetbrains.kotlin.jvm") version "2.4.21"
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
  }
  // The oldest IDE the plugin supports, and the latest.
  pluginVerification {
    ides {
      create(IntelliJPlatformType.IntellijIdea, "2025.3")
      create(IntelliJPlatformType.IntellijIdea, "2026.3.2")
    }
  }
}
