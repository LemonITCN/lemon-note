#!/usr/bin/env python3
"""生成 lemon-note-mobile/ios/LemonNote.xcodeproj（docs/desktop.md §19.4）。

不依赖 XcodeGen：工程用「文件系统同步文件夹」（Xcode 16 起的 PBXFileSystemSynchronizedRootGroup），
LemonNote/ 目录里的源码与资源自动纳入，增删文件不用改工程。本脚本只在下列情况需要重跑：
  - 改了构建设置；
  - mobilecore 的 lemon-note-mobile/build/core/LemonNoteCore.xcframework（scripts/build-mobilecore.sh 产出）出现或消失（有它才链接进来，代码里用 #if canImport 判断）。

用法：python3 lemon-note-mobile/scripts/gen-xcodeproj.py
"""
import hashlib
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
IOS = os.path.normpath(os.path.join(HERE, "..", "ios"))
PROJ = os.path.join(IOS, "LemonNote.xcodeproj")
XCFRAMEWORK = os.path.normpath(os.path.join(IOS, "..", "build", "core", "LemonNoteCore.xcframework"))


def oid(name: str) -> str:
    """稳定的 24 位对象 id（按名字哈希，重复生成结果不变，便于 git 对比）。"""
    return hashlib.sha1(name.encode()).hexdigest()[:24].upper()


def main() -> int:
    has_core = os.path.isdir(XCFRAMEWORK)
    ids = {k: oid("lemonnote." + k) for k in [
        "project", "main_group", "products_group", "frameworks_group", "app_ref", "sync_group", "support_group", "infoplist_ref",
        "target", "sources_phase", "frameworks_phase", "resources_phase", "script_phase",
        "proj_configs", "proj_debug", "proj_release", "target_configs", "target_debug", "target_release",
        "pkg_ref", "pkg_dep", "pkg_build", "core_ref", "core_build", "sync_exceptions",
    ]}

    common_build = {
        "ALWAYS_SEARCH_USER_PATHS": "NO",
        "CLANG_ENABLE_MODULES": "YES",
        "CLANG_ENABLE_OBJC_ARC": "YES",
        "ENABLE_STRICT_OBJC_MSGSEND": "YES",
        "GCC_NO_COMMON_BLOCKS": "YES",
        "IPHONEOS_DEPLOYMENT_TARGET": "16.0",
        "SDKROOT": "iphoneos",
        "SWIFT_VERSION": "6.0",
        "ENABLE_USER_SCRIPT_SANDBOXING": "NO",
    }
    debug_extra = {"ONLY_ACTIVE_ARCH": "YES", "SWIFT_OPTIMIZATION_LEVEL": '"-Onone"', "DEBUG_INFORMATION_FORMAT": "dwarf",
                   "SWIFT_ACTIVE_COMPILATION_CONDITIONS": '"DEBUG $(inherited)"', "GCC_OPTIMIZATION_LEVEL": "0"}
    release_extra = {"SWIFT_OPTIMIZATION_LEVEL": '"-Osize"', "SWIFT_COMPILATION_MODE": "wholemodule", "VALIDATE_PRODUCT": "YES",
                     "DEBUG_INFORMATION_FORMAT": '"dwarf-with-dsym"'}
    target_build = {
        "PRODUCT_NAME": "LemonNote",
        "PRODUCT_BUNDLE_IDENTIFIER": "cn.lemonit.note",
        "INFOPLIST_FILE": "Support/Info.plist",
        "TARGETED_DEVICE_FAMILY": '"1,2"',
        "ASSETCATALOG_COMPILER_APPICON_NAME": "AppIcon",
        "ASSETCATALOG_COMPILER_GLOBAL_ACCENT_COLOR_NAME": "AccentColor",
        "CODE_SIGN_STYLE": "Automatic",
        "CURRENT_PROJECT_VERSION": "1",
        "MARKETING_VERSION": "0.1.0",
        "LD_RUNPATH_SEARCH_PATHS": '"$(inherited) @executable_path/Frameworks"',
        "SWIFT_DEFAULT_ACTOR_ISOLATION": "MainActor",
        "SWIFT_STRICT_CONCURRENCY": "complete",
        "SWIFT_EMIT_LOC_STRINGS": "NO",
        "SUPPORTS_MACCATALYST": "NO",
        "SUPPORTS_MAC_DESIGNED_FOR_IPHONE_IPAD": "NO",
        "DEVELOPMENT_TEAM": '""',
    }
    if has_core:
        # gomobile 产物是静态库框架，Go 运行时需要 libresolv
        target_build["OTHER_LDFLAGS"] = '"$(inherited) -lresolv"'
        target_build["FRAMEWORK_SEARCH_PATHS"] = '"$(inherited) $(PROJECT_DIR)/../build/core"'

    def settings(d):
        return "".join(f"\t\t\t\t{k} = {v};\n" for k, v in sorted(d.items()))

    core_file_ref = ""
    core_build_file = ""
    core_in_group = ""
    core_in_phase = ""
    if has_core:
        core_file_ref = (f'\t\t{ids["core_ref"]} /* LemonNoteCore.xcframework */ = {{isa = PBXFileReference; lastKnownFileType = wrapper.xcframework; '
                         f'path = ../build/core/LemonNoteCore.xcframework; sourceTree = "<group>"; }};\n')
        core_build_file = (f'\t\t{ids["core_build"]} /* LemonNoteCore.xcframework in Frameworks */ = {{isa = PBXBuildFile; '
                           f'fileRef = {ids["core_ref"]} /* LemonNoteCore.xcframework */; }};\n')
        core_in_group = f'\t\t\t\t{ids["core_ref"]} /* LemonNoteCore.xcframework */,\n'
        core_in_phase = f'\t\t\t\t{ids["core_build"]} /* LemonNoteCore.xcframework in Frameworks */,\n'

    script = ('"\\"${PROJECT_DIR}/../scripts/copy-strings.sh\\"\\n"')

    pbx = f"""// !$*UTF8*$!
{{
\tarchiveVersion = 1;
\tclasses = {{
\t}};
\tobjectVersion = 77;
\tobjects = {{

/* Begin PBXBuildFile section */
\t\t{ids["pkg_build"]} /* LemonNoteShared in Frameworks */ = {{isa = PBXBuildFile; productRef = {ids["pkg_dep"]} /* LemonNoteShared */; }};
{core_build_file}/* End PBXBuildFile section */

/* Begin PBXFileReference section */
\t\t{ids["app_ref"]} /* LemonNote.app */ = {{isa = PBXFileReference; explicitFileType = wrapper.application; includeInIndex = 0; path = LemonNote.app; sourceTree = BUILT_PRODUCTS_DIR; }};
\t\t{ids["infoplist_ref"]} /* Info.plist */ = {{isa = PBXFileReference; lastKnownFileType = text.plist.xml; path = Info.plist; sourceTree = "<group>"; }};
{core_file_ref}/* End PBXFileReference section */

/* Begin PBXFileSystemSynchronizedRootGroup section */
\t\t{ids["sync_group"]} /* LemonNote */ = {{
\t\t\tisa = PBXFileSystemSynchronizedRootGroup;
\t\t\tpath = LemonNote;
\t\t\tsourceTree = "<group>";
\t\t}};
/* End PBXFileSystemSynchronizedRootGroup section */

/* Begin PBXFrameworksBuildPhase section */
\t\t{ids["frameworks_phase"]} /* Frameworks */ = {{
\t\t\tisa = PBXFrameworksBuildPhase;
\t\t\tbuildActionMask = 2147483647;
\t\t\tfiles = (
\t\t\t\t{ids["pkg_build"]} /* LemonNoteShared in Frameworks */,
{core_in_phase}\t\t\t);
\t\t\trunOnlyForDeploymentPostprocessing = 0;
\t\t}};
/* End PBXFrameworksBuildPhase section */

/* Begin PBXGroup section */
\t\t{ids["main_group"]} = {{
\t\t\tisa = PBXGroup;
\t\t\tchildren = (
\t\t\t\t{ids["sync_group"]} /* LemonNote */,
\t\t\t\t{ids["support_group"]} /* Support */,
\t\t\t\t{ids["frameworks_group"]} /* Frameworks */,
\t\t\t\t{ids["products_group"]} /* Products */,
\t\t\t);
\t\t\tsourceTree = "<group>";
\t\t}};
\t\t{ids["support_group"]} /* Support */ = {{
\t\t\tisa = PBXGroup;
\t\t\tchildren = (
\t\t\t\t{ids["infoplist_ref"]} /* Info.plist */,
\t\t\t);
\t\t\tpath = Support;
\t\t\tsourceTree = "<group>";
\t\t}};
\t\t{ids["frameworks_group"]} /* Frameworks */ = {{
\t\t\tisa = PBXGroup;
\t\t\tchildren = (
{core_in_group}\t\t\t);
\t\t\tname = Frameworks;
\t\t\tsourceTree = "<group>";
\t\t}};
\t\t{ids["products_group"]} /* Products */ = {{
\t\t\tisa = PBXGroup;
\t\t\tchildren = (
\t\t\t\t{ids["app_ref"]} /* LemonNote.app */,
\t\t\t);
\t\t\tname = Products;
\t\t\tsourceTree = "<group>";
\t\t}};
/* End PBXGroup section */

/* Begin PBXNativeTarget section */
\t\t{ids["target"]} /* LemonNote */ = {{
\t\t\tisa = PBXNativeTarget;
\t\t\tbuildConfigurationList = {ids["target_configs"]} /* Build configuration list for PBXNativeTarget "LemonNote" */;
\t\t\tbuildPhases = (
\t\t\t\t{ids["sources_phase"]} /* Sources */,
\t\t\t\t{ids["frameworks_phase"]} /* Frameworks */,
\t\t\t\t{ids["resources_phase"]} /* Resources */,
\t\t\t\t{ids["script_phase"]} /* 复制文案 */,
\t\t\t);
\t\t\tbuildRules = (
\t\t\t);
\t\t\tdependencies = (
\t\t\t);
\t\t\tfileSystemSynchronizedGroups = (
\t\t\t\t{ids["sync_group"]} /* LemonNote */,
\t\t\t);
\t\t\tname = LemonNote;
\t\t\tpackageProductDependencies = (
\t\t\t\t{ids["pkg_dep"]} /* LemonNoteShared */,
\t\t\t);
\t\t\tproductName = LemonNote;
\t\t\tproductReference = {ids["app_ref"]} /* LemonNote.app */;
\t\t\tproductType = "com.apple.product-type.application";
\t\t}};
/* End PBXNativeTarget section */

/* Begin PBXProject section */
\t\t{ids["project"]} /* Project object */ = {{
\t\t\tisa = PBXProject;
\t\t\tattributes = {{
\t\t\t\tBuildIndependentTargetsInParallel = 1;
\t\t\t\tLastSwiftUpdateCheck = 2700;
\t\t\t\tLastUpgradeCheck = 2700;
\t\t\t}};
\t\t\tbuildConfigurationList = {ids["proj_configs"]} /* Build configuration list for PBXProject "LemonNote" */;
\t\t\tdevelopmentRegion = "zh-Hans";
\t\t\thasScannedForEncodings = 0;
\t\t\tknownRegions = (
\t\t\t\t"zh-Hans",
\t\t\t\ten,
\t\t\t\tBase,
\t\t\t);
\t\t\tmainGroup = {ids["main_group"]};
\t\t\tminimizedProjectReferenceProxies = 1;
\t\t\tpackageReferences = (
\t\t\t\t{ids["pkg_ref"]} /* XCLocalSwiftPackageReference "Packages/LemonNoteShared" */,
\t\t\t);
\t\t\tpreferredProjectObjectVersion = 77;
\t\t\tproductRefGroup = {ids["products_group"]} /* Products */;
\t\t\tprojectDirPath = "";
\t\t\tprojectRoot = "";
\t\t\ttargets = (
\t\t\t\t{ids["target"]} /* LemonNote */,
\t\t\t);
\t\t}};
/* End PBXProject section */

/* Begin PBXResourcesBuildPhase section */
\t\t{ids["resources_phase"]} /* Resources */ = {{
\t\t\tisa = PBXResourcesBuildPhase;
\t\t\tbuildActionMask = 2147483647;
\t\t\tfiles = (
\t\t\t);
\t\t\trunOnlyForDeploymentPostprocessing = 0;
\t\t}};
/* End PBXResourcesBuildPhase section */

/* Begin PBXShellScriptBuildPhase section */
\t\t{ids["script_phase"]} /* 复制文案 */ = {{
\t\t\tisa = PBXShellScriptBuildPhase;
\t\t\talwaysOutOfDate = 1;
\t\t\tbuildActionMask = 2147483647;
\t\t\tfiles = (
\t\t\t);
\t\t\tinputPaths = (
\t\t\t);
\t\t\tname = "复制文案";
\t\t\toutputPaths = (
\t\t\t);
\t\t\trunOnlyForDeploymentPostprocessing = 0;
\t\t\tshellPath = /bin/sh;
\t\t\tshellScript = {script};
\t\t}};
/* End PBXShellScriptBuildPhase section */

/* Begin PBXSourcesBuildPhase section */
\t\t{ids["sources_phase"]} /* Sources */ = {{
\t\t\tisa = PBXSourcesBuildPhase;
\t\t\tbuildActionMask = 2147483647;
\t\t\tfiles = (
\t\t\t);
\t\t\trunOnlyForDeploymentPostprocessing = 0;
\t\t}};
/* End PBXSourcesBuildPhase section */

/* Begin XCBuildConfiguration section */
\t\t{ids["proj_debug"]} /* Debug */ = {{
\t\t\tisa = XCBuildConfiguration;
\t\t\tbuildSettings = {{
{settings({**common_build, **debug_extra})}\t\t\t}};
\t\t\tname = Debug;
\t\t}};
\t\t{ids["proj_release"]} /* Release */ = {{
\t\t\tisa = XCBuildConfiguration;
\t\t\tbuildSettings = {{
{settings({**common_build, **release_extra})}\t\t\t}};
\t\t\tname = Release;
\t\t}};
\t\t{ids["target_debug"]} /* Debug */ = {{
\t\t\tisa = XCBuildConfiguration;
\t\t\tbuildSettings = {{
{settings(target_build)}\t\t\t}};
\t\t\tname = Debug;
\t\t}};
\t\t{ids["target_release"]} /* Release */ = {{
\t\t\tisa = XCBuildConfiguration;
\t\t\tbuildSettings = {{
{settings(target_build)}\t\t\t}};
\t\t\tname = Release;
\t\t}};
/* End XCBuildConfiguration section */

/* Begin XCConfigurationList section */
\t\t{ids["proj_configs"]} /* Build configuration list for PBXProject "LemonNote" */ = {{
\t\t\tisa = XCConfigurationList;
\t\t\tbuildConfigurations = (
\t\t\t\t{ids["proj_debug"]} /* Debug */,
\t\t\t\t{ids["proj_release"]} /* Release */,
\t\t\t);
\t\t\tdefaultConfigurationIsVisible = 0;
\t\t\tdefaultConfigurationName = Release;
\t\t}};
\t\t{ids["target_configs"]} /* Build configuration list for PBXNativeTarget "LemonNote" */ = {{
\t\t\tisa = XCConfigurationList;
\t\t\tbuildConfigurations = (
\t\t\t\t{ids["target_debug"]} /* Debug */,
\t\t\t\t{ids["target_release"]} /* Release */,
\t\t\t);
\t\t\tdefaultConfigurationIsVisible = 0;
\t\t\tdefaultConfigurationName = Release;
\t\t}};
/* End XCConfigurationList section */

/* Begin XCLocalSwiftPackageReference section */
\t\t{ids["pkg_ref"]} /* XCLocalSwiftPackageReference "Packages/LemonNoteShared" */ = {{
\t\t\tisa = XCLocalSwiftPackageReference;
\t\t\trelativePath = Packages/LemonNoteShared;
\t\t}};
/* End XCLocalSwiftPackageReference section */

/* Begin XCSwiftPackageProductDependency section */
\t\t{ids["pkg_dep"]} /* LemonNoteShared */ = {{
\t\t\tisa = XCSwiftPackageProductDependency;
\t\t\tpackage = {ids["pkg_ref"]} /* XCLocalSwiftPackageReference "Packages/LemonNoteShared" */;
\t\t\tproductName = LemonNoteShared;
\t\t}};
/* End XCSwiftPackageProductDependency section */
\t}};
\trootObject = {ids["project"]} /* Project object */;
}}
"""
    os.makedirs(PROJ, exist_ok=True)
    with open(os.path.join(PROJ, "project.pbxproj"), "w", encoding="utf-8") as f:
        f.write(pbx)
    # 共享 scheme，xcodebuild -scheme LemonNote 直接可用
    schemes = os.path.join(PROJ, "xcshareddata", "xcschemes")
    os.makedirs(schemes, exist_ok=True)
    with open(os.path.join(schemes, "LemonNote.xcscheme"), "w", encoding="utf-8") as f:
        f.write(f"""<?xml version="1.0" encoding="UTF-8"?>
<Scheme LastUpgradeVersion = "2700" version = "1.7">
   <BuildAction parallelizeBuildables = "YES" buildImplicitDependencies = "YES">
      <BuildActionEntries>
         <BuildActionEntry buildForTesting = "YES" buildForRunning = "YES" buildForProfiling = "YES" buildForArchiving = "YES" buildForAnalyzing = "YES">
            <BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "{ids["target"]}" BuildableName = "LemonNote.app" BlueprintName = "LemonNote" ReferencedContainer = "container:LemonNote.xcodeproj">
            </BuildableReference>
         </BuildActionEntry>
      </BuildActionEntries>
   </BuildAction>
   <TestAction buildConfiguration = "Debug" selectedDebuggerIdentifier = "Xcode.DebuggerFoundation.Debugger.LLDB" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" shouldUseLaunchSchemeArgsEnv = "YES">
   </TestAction>
   <LaunchAction buildConfiguration = "Debug" selectedDebuggerIdentifier = "Xcode.DebuggerFoundation.Debugger.LLDB" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" launchStyle = "0" useCustomWorkingDirectory = "NO" ignoresPersistentStateOnLaunch = "NO" debugDocumentVersioning = "YES" debugServiceExtension = "internal" allowLocationSimulation = "YES">
      <BuildableProductRunnable runnableDebuggingMode = "0">
         <BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "{ids["target"]}" BuildableName = "LemonNote.app" BlueprintName = "LemonNote" ReferencedContainer = "container:LemonNote.xcodeproj">
         </BuildableReference>
      </BuildableProductRunnable>
   </LaunchAction>
   <ProfileAction buildConfiguration = "Release" shouldUseLaunchSchemeArgsEnv = "YES" savedToolIdentifier = "" useCustomWorkingDirectory = "NO" debugDocumentVersioning = "YES">
   </ProfileAction>
   <AnalyzeAction buildConfiguration = "Debug">
   </AnalyzeAction>
   <ArchiveAction buildConfiguration = "Release" revealArchiveInOrganizer = "YES">
   </ArchiveAction>
</Scheme>
""")
    print(("已生成（含 LemonNoteCore.xcframework）" if has_core else "已生成（未找到 LemonNoteCore.xcframework，按无核心构建）") + "：" + PROJ)
    return 0


if __name__ == "__main__":
    sys.exit(main())
