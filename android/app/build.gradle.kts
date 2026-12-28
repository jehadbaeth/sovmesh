plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

android {
    namespace = "io.github.jehadbaeth.sovmesh"
    compileSdk = 36
    defaultConfig {
        applicationId = "io.github.jehadbaeth.sovmesh"
        minSdk = 25 // Fire OS 6 on many Fire TV sticks
        targetSdk = 36
        versionCode = 22
        versionName = "0.16.0"
    }
    // The key stays with the person who publishes, see packaging/new-android-key.sh.
    val key = System.getenv("ANDROID_KEYSTORE_FILE")
    if (key != null) signingConfigs.create("release") {
        storeFile = file(key)
        storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
        keyAlias = "sovmesh"
        keyPassword = storePassword
    }
    buildTypes { release { signingConfig = signingConfigs.findByName("release"); isMinifyEnabled = true; proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro") } }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    buildFeatures { compose = true }
    lint { fatal += "NewApi" } // so that no release calls what an old Android does not have
    sourceSets["main"].kotlin.directories.add("../../ui/src") // shared with the desktop app
    sourceSets["main"].resources.directories.add("../../ui/res") // the language files
}

dependencies {
    implementation(files("libs/mesh.aar")) // made by ../build-go.sh
    implementation(platform("androidx.compose:compose-bom:2026.05.00"))
    implementation("androidx.compose.material3:material3")
    implementation("androidx.activity:activity-compose:1.12.4")
    implementation("com.journeyapps:zxing-android-embedded:4.3.0")
}
