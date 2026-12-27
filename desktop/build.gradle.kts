import org.jetbrains.compose.desktop.application.dsl.TargetFormat

plugins {
    kotlin("jvm") version "2.5.0"
    kotlin("plugin.compose") version "2.5.0"
    id("org.jetbrains.compose") version "1.13.0"
}

kotlin { compilerOptions { jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17) } }
java { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
sourceSets["main"].kotlin.srcDir("../ui/src") // shared with the Android app
sourceSets["main"].resources.srcDir("../ui/res") // the language files

dependencies {
    implementation(compose.desktop.currentOs)
    implementation("org.jetbrains.compose.material3:material3:1.13.0")
    implementation("org.json:json:20250517") // the same interface as on Android
    implementation("com.google.zxing:core:3.5.4")
    // The icon near the clock, see Tray.kt.
    implementation("com.github.hypfvieh:dbus-java-core:5.2.2")
    implementation("com.github.hypfvieh:dbus-java-transport-native-unixsocket:5.2.2")
    runtimeOnly("org.slf4j:slf4j-nop:2.0.17")
    testImplementation(kotlin("test"))
    testImplementation("org.jetbrains.compose.ui:ui-test:1.13.0")
    testImplementation("com.google.zxing:javase:3.5.4")
}

tasks.test { useJUnitPlatform(); systemProperty("user.language", "en"); testLogging { showStandardStreams = true } }

compose.desktop.application {
    // Small: this window needs little, and it stays open in the tray all day.
    jvmArgs("-Xmx192m", "-XX:+UseSerialGC", "-XX:TieredStopAtLevel=1", "-Xss512k")
    mainClass = "io.github.jehadbaeth.sovmesh.MainKt"
    nativeDistributions {
        packageName = "sovmesh"
        modules("jdk.security.auth", "jdk.unsupported") // for the desktop bus
        packageVersion = "1.0.0" // some package formats refuse a leading 0
        description = "Connects your own devices"
        targetFormats(TargetFormat.Deb, TargetFormat.Rpm)
        appResourcesRootDir.set(layout.projectDirectory.dir("resources")) // the mesh program, see build.sh
        windows { iconFile.set(file("icon.ico")) }
        macOS { bundleID = "io.github.jehadbaeth.sovmesh"; file("build/icon.icns").takeIf { it.exists() }?.let { iconFile.set(it) } }
        linux { iconFile.set(file("src/main/resources/icon.png")) }
    }
}
