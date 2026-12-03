# 核心 aar（gomobile bind）：Java 侧类经反射加载（CoreBridge），Go 侧经 JNI 回调，全部保留
-keep class mobilecore.** { *; }
-keep class go.** { *; }
-dontwarn mobilecore.**
-dontwarn go.**
