plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "io.github.jehadbaeth.homemesh"
    compileSdk = 36
    defaultConfig {
        applicationId = "io.github.jehadbaeth.homemesh"
        minSdk = 26
        targetSdk = 36
        versionCode = 3
        versionName = "0.4.0"
    }
    buildTypes { release { isMinifyEnabled = true; proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro") } }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    buildFeatures { compose = true }
    sourceSets["main"].kotlin.directories.add("../../ui/src") // shared with the desktop app
}

dependencies {
    implementation(files("libs/mesh.aar")) // made by ../build-go.sh
    implementation(platform("androidx.compose:compose-bom:2026.05.00"))
    implementation("androidx.compose.material3:material3")
    implementation("androidx.activity:activity-compose:1.12.4")
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
}
