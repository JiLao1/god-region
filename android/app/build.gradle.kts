plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
    id("org.jetbrains.kotlin.plugin.serialization")
}

android {
    namespace = "app.godregion.mobile"
    compileSdk = 37

    defaultConfig {
        applicationId = "app.godregion.mobile"
        minSdk = 26
        targetSdk = 36
        versionCode = 36
        versionName = "0.2.24"
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildTypes {
        debug {
            // The debug build may point at a development server; release must
            // use the configured production address.
            buildConfigField("String", "API_BASE", "\"https://api.2553385.dpdns.org\"")
        }
        release {
            isMinifyEnabled = false
            buildConfigField("String", "API_BASE", "\"https://api.2553385.dpdns.org\"")
        }
    }
    buildFeatures { compose = true; buildConfig = true }

    testOptions {
        unitTests.isReturnDefaultValues = true
    }
}

dependencies {
    implementation(platform("androidx.compose:compose-bom:2026.09.00"))
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-tooling-preview")
    debugImplementation("androidx.compose.ui:ui-tooling")

    implementation("androidx.activity:activity-compose:1.12.0")
    implementation("androidx.core:core-ktx:1.17.0")
    // Camera images carry their orientation in EXIF, which BitmapFactory ignores
    // before API 28 — without this an avatar can arrive sideways.
    implementation("androidx.exifinterface:exifinterface:1.4.1")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.9.4")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.9.4")
    implementation("androidx.navigation:navigation-compose:2.9.5")

    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.9.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("com.squareup.okhttp3:okhttp:5.2.1")
    implementation("androidx.datastore:datastore-preferences:1.1.7")
    implementation("androidx.security:security-crypto:1.1.0")
    implementation("io.coil-kt.coil3:coil-compose:3.3.0")
    implementation("io.coil-kt.coil3:coil-network-okhttp:3.3.0")

    // The timetable adapter is pure Kotlin, so it is covered by plain JVM tests
    // rather than instrumented ones: they run fast and need no device.
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.9.0")
    // Android ships org.json but the JVM test runtime stubs it out, which would
    // make the decoder tests pass vacuously. A real implementation is used here.
    testImplementation("org.json:json:20240303")
    // The timetable extraction scripts are JavaScript that cannot be exercised
    // by Kotlin tests, and they fail silently — "no data" for a real page is
    // indistinguishable from a page that holds none. Rhino runs them against
    // fixture pages so a broken script fails here instead of on a phone.
    testImplementation("org.mozilla:rhino:1.7.15")
}
