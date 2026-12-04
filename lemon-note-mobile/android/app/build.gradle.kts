import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

// 仓库根（lemon-note/），文案与图标的兜底副本从这里取
val repoRoot = rootProject.projectDir.resolve("../..").normalize()
val generatedAssets = layout.buildDirectory.dir("generated/lemon-assets")

// 本仓库的提交数（版本号用）；不是 git 仓库时为 null
val gitCommitCount: Int? = runCatching {
    providers.exec {
        commandLine("git", "-C", rootProject.projectDir.path, "rev-list", "--count", "HEAD")
        isIgnoreExitValue = true
    }.standardOutput.asText.get().trim().toIntOrNull()
}.getOrNull()

// 文案以运行时 core.strings 为准（§12.2）；这里把同一份 JSON 与网页版图标源打进 assets，
// 只在核心还没接上对应方法（not_implemented）时兜底，保证界面不出现空白键名。
val syncLemonAssets by tasks.registering(Sync::class) {
    description = "复制文案 JSON 与网页版图标源到 assets（兜底用）"
    from(repoRoot.resolve("lemon-note-service/internal/desktop/strings")) {
        include("web.*.json", "desktop.*.json", "android.*.json")
        into("strings")
    }
    from(repoRoot.resolve("lemon-note-console/src/components/icons")) {
        include("icons.ts")
        into("icons")
    }
    into(generatedAssets)
}

android {
    namespace = "cn.lemonit.note"
    compileSdk = 36

    defaultConfig {
        applicationId = "cn.lemonit.note"
        minSdk = 26
        targetSdk = 36
        versionCode = System.getenv("LEMON_NOTE_VERSION_CODE")?.toIntOrNull() ?: gitCommitCount?.let { 1000 + it } ?: 1
        versionName = System.getenv("LEMON_NOTE_VERSION_NAME")?.takeIf { it.isNotBlank() } ?: gitCommitCount?.let { "0.1.$it" } ?: "0.1.0"
        ndk {
            // gomobile 产出的核心库架构；模拟器不用，只留真机常见的两种
            abiFilters += setOf("arm64-v8a", "armeabi-v7a")
        }
    }

    // 发布签名：永远只用同一把正式密钥（2026-12-04 生成，证书 SHA-256 见 lemon-note-mobile/android/release-cert.sha256），
    // 绝不用调试签名、绝不换密钥——换了签名用户就无法覆盖升级。
    // 来源优先级：环境变量 LEMON_NOTE_KEYSTORE（CI 从 GitHub Secrets 解出）> 仓库根目录 .secrets/android-release（本机备份，已 gitignore）。
    // 两处都没有时，任何 release 任务直接失败。
    val localSecrets = rootProject.file("../../.secrets/android-release")
    val envKeystore = System.getenv("LEMON_NOTE_KEYSTORE")?.let { file(it) }?.takeIf { it.isFile }
    val localKeystore = File(localSecrets, "lemon-note-release.p12").takeIf { it.isFile }
    val releaseKeystore = envKeystore ?: localKeystore
    val releasePassword = if (envKeystore != null) System.getenv("LEMON_NOTE_KEYSTORE_PASSWORD")
        else File(localSecrets, "keystore-password.txt").takeIf { it.isFile }?.readText()?.trim()
    val releaseAlias = (if (envKeystore != null) System.getenv("LEMON_NOTE_KEY_ALIAS") else null) ?: "lemon-note"
    signingConfigs {
        if (releaseKeystore != null && !releasePassword.isNullOrEmpty()) {
            create("release") {
                storeFile = releaseKeystore
                storePassword = releasePassword
                keyAlias = releaseAlias
                keyPassword = System.getenv("LEMON_NOTE_KEY_PASSWORD") ?: releasePassword
                storeType = "PKCS12"
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = signingConfigs.findByName("release")
        }
    }

    sourceSets["main"].assets.srcDir(generatedAssets)

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
    }

    packaging {
        resources.excludes += setOf("/META-INF/{AL2.0,LGPL2.1}", "/META-INF/versions/9/OSGI-INF/MANIFEST.MF")
        jniLibs.useLegacyPackaging = false
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
        unitTests.all { it.maxHeapSize = "2g" }
    }

    lint {
        // 文案来自核心，不是 Android 资源；关掉对硬编码字符串的检查以外保持默认
        disable += setOf("SetTextI18n", "HardcodedText")
        abortOnError = false
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_17)
    }
}

tasks.named("preBuild") { dependsOn(syncLemonAssets) }

dependencies {
    // 核心（gomobile bind 产出的 lemon-note-core.aar，scripts/build-core-aar.sh 放到 app/libs/）。
    // 没有 aar 时照常编译，运行时提示「核心未打包」（CoreBridge 用反射加载）。
    implementation(fileTree("libs") { include("*.aar", "*.jar") })

    val composeBom = platform("androidx.compose:compose-bom:2025.04.01")
    implementation(composeBom)
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.ui:ui-tooling-preview")
    debugImplementation("androidx.compose.ui:ui-tooling")

    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.activity:activity-compose:1.10.1")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.7")
    implementation("androidx.lifecycle:lifecycle-process:2.8.7")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.7")
    implementation("androidx.work:work-runtime-ktx:2.10.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.jetbrains.kotlinx:kotlinx-coroutines-test:1.10.2")
}

// 没有正式签名时，release 任务（assembleRelease、bundleRelease 等）一律失败，不允许产出调试签名的发布包。
gradle.taskGraph.whenReady {
    val wantsRelease = allTasks.any { it.project == project && it.name.contains("Release") && !it.name.contains("UnitTest") && !it.name.startsWith("lint") }
    if (wantsRelease && android.signingConfigs.findByName("release") == null) {
        throw GradleException(
            "没有安卓正式签名密钥：设置 LEMON_NOTE_KEYSTORE / LEMON_NOTE_KEYSTORE_PASSWORD（CI 从 GitHub Secrets 解出），" +
                "或在仓库根目录放 .secrets/android-release/。发布包绝不允许用调试签名。"
        )
    }
}
