plugins {
    alias(libs.plugins.kotlin.jvm) apply false
    alias(libs.plugins.kotlin.serialization) apply false
    alias(libs.plugins.vanniktech.publish) apply false
    alias(libs.plugins.ktfmt) apply false
}

// Every published module also goes to GitHub Packages, next to Maven Central. The task is
// publishAllPublicationsToGitHubPackagesRepository; credentials come from the
// GitHubPackagesUsername / GitHubPackagesPassword properties (ORG_GRADLE_PROJECT_* in
// release.yml) and are only required when that task runs.
subprojects {
  plugins.withId("com.vanniktech.maven.publish") {
    extensions.configure<PublishingExtension> {
      repositories {
        maven {
          name = "GitHubPackages"
          url = uri("https://maven.pkg.github.com/dejanradmanovic/event-spec")
          credentials(PasswordCredentials::class)
        }
      }
    }
  }
}
