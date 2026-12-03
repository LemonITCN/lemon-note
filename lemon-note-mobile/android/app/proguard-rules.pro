# 核心 aar（gomobile bind，Java 包 cn.lemonit.note.core.mobilecore）：Java 侧类经反射加载（MobileCoreTransport），
# Go 侧经 JNI 回调，全部保留
-keep class cn.lemonit.note.core.mobilecore.** { *; }
-keep class go.** { *; }
-dontwarn cn.lemonit.note.core.mobilecore.**
-dontwarn go.**
