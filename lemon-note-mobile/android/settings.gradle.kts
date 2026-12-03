// Lemon Note 安卓端（docs/desktop.md §19）。本机构建先走阿里云镜像；CI（环境变量 CI=true，例如 GitHub Actions）只用官方仓库——
// 镜像回 5xx 时 Gradle 会直接失败而不是回落到下一个仓库。
pluginManagement {
    repositories {
        if (System.getenv("CI") != "true") {
            maven("https://maven.aliyun.com/repository/google")
            maven("https://maven.aliyun.com/repository/gradle-plugin")
        }
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}

val useMirror = System.getenv("CI") != "true"

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        if (useMirror) {
            maven("https://maven.aliyun.com/repository/google")
            maven("https://maven.aliyun.com/repository/public")
        }
        google()
        mavenCentral()
    }
}

rootProject.name = "LemonNote"
include(":app")
