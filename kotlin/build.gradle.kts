plugins {
    kotlin("jvm") version "2.2.21"
    kotlin("plugin.jpa") version "2.2.21"
    application
}

repositories {
    mavenCentral()
}

dependencies {
    implementation("org.hibernate.orm:hibernate-core:7.4.17.Final")
    implementation("org.postgresql:postgresql:42.7.15")
    // Hibernate reads and writes JSON columns through Jackson.
    implementation("com.fasterxml.jackson.core:jackson-databind:2.20.1")
}

application {
    mainClass.set("poc.MainKt")
}

// Kotlin 2.2 compiles up to JVM 24; pin the target so any JDK from 21 up can run the build.
java {
    sourceCompatibility = JavaVersion.VERSION_21
    targetCompatibility = JavaVersion.VERSION_21
}
kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_21)
    }
}
