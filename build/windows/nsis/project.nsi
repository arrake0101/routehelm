Unicode true
SetCompressor /SOLID lzma
SetCompressorDictSize 64

####
## Please note: Template replacements don't work in this file. They are provided with default defines like
## mentioned underneath.
## If the keyword is not defined, "wails_tools.nsh" will populate them.
## If they are defined here, "wails_tools.nsh" will not touch them. This allows you to use this project.nsi manually
## from outside of Wails for debugging and development of the installer.
## 
## For development first make a wails nsis build to populate the "wails_tools.nsh":
## > wails build --target windows/amd64 --nsis
## Then you can call makensis on this file with specifying the path to your binary:
## For a AMD64 only installer:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app.exe
## For a ARM64 only installer:
## > makensis -DARG_WAILS_ARM64_BINARY=..\..\bin\app.exe
## For a installer with both architectures:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\app-amd64.exe -DARG_WAILS_ARM64_BINARY=..\..\bin\app-arm64.exe
####
## The following information is taken from the wails_tools.nsh file, but they can be overwritten here.
####
## !define INFO_PROJECTNAME    "my-project" # Default "routehelm"
## !define INFO_COMPANYNAME    "My Company" # Default "My Company"
## !define INFO_PRODUCTNAME    "My Product Name" # Default "My Product"
## !define INFO_PRODUCTVERSION "1.0.0"     # Default "0.1.0"
## !define INFO_COPYRIGHT      "(c) Now, My Company" # Default "© 2026, My Company"
###
## !define PRODUCT_EXECUTABLE  "Application.exe"      # Default "${INFO_PROJECTNAME}.exe"
## !define UNINST_KEY_NAME     "UninstKeyInRegistry"  # Default "${INFO_COMPANYNAME}${INFO_PRODUCTNAME}"
####
## !define REQUEST_EXECUTION_LEVEL "admin"            # Default "admin"  see also https://nsis.sourceforge.io/Docs/Chapter4.html
## !define WAILS_INSTALL_SCOPE     "user"             # Default "machine" - set to "user" for per-user install ($LOCALAPPDATA) without UAC prompt
####
## Include the wails tools
####
!include "wails_tools.nsh"
!include "LogicLib.nsh"
!include "webview2_install.nsh"

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
# !define MUI_WELCOMEFINISHPAGE_BITMAP "resources\leftimage.bmp" #Include this to add a bitmap on the left side of the Welcome Page. Must be a size of 164x314
!define MUI_FINISHPAGE_NOAUTOCLOSE # Wait on the INSTFILES page so the user can take a look into the details of the installation steps
!define MUI_ABORTWARNING # This will warn the user if they exit from the installer.

!insertmacro MUI_PAGE_WELCOME # Welcome to the installer page.
# !insertmacro MUI_PAGE_LICENSE "resources\eula.txt" # Adds a EULA page to the installer
!insertmacro MUI_PAGE_DIRECTORY # In which folder install page.
!insertmacro MUI_PAGE_INSTFILES # Installing page.
!insertmacro MUI_PAGE_FINISH # Finished installation page.

!insertmacro MUI_UNPAGE_INSTFILES # Uninstalling page

!insertmacro MUI_LANGUAGE "English" # Set the Language of the installer

## The following two statements can be used to sign the installer and the uninstaller. The path to the binaries are provided in %1
#!uninstfinalize 'signtool --file "%1"'
#!finalize 'signtool --file "%1"'

Name "${INFO_PRODUCTNAME}"
!ifdef ARG_OUT_FILE
    OutFile "${ARG_OUT_FILE}"
!else
    OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe" # Name of the installer's file.
!endif
!if "${WAILS_INSTALL_SCOPE}" == "user"
    InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
!else
    InstallDir "$PROGRAMFILES64\${INFO_COMPANYNAME}\${INFO_PRODUCTNAME}"
!endif
ShowInstDetails show # This will always show the installation details.

Function .onInit
   !insertmacro wails.checkArchitecture
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro routehelm.webview2runtime

    SetOutPath $INSTDIR
    
    !insertmacro wails.files

    !ifdef ARG_BUNDLE_BIN_DIR
        ; Always bundle routehelm-service.exe alongside the app binary.
        ; Slim (default, -DRH_BUNDLE_SINGBOX=0) omits sing-box.exe/wintun.dll/GPL-3.0 notice;
        ; Offline Full (-DRH_BUNDLE_SINGBOX=1) requires and bundles all official sing-box sidecars.
        ; Upgrading Full -> Slim or Slim -> Slim overwrites only packaged binaries and NEVER deletes
        ; user <DataDir>, <CacheDir>, or existing sidecars already present in $INSTDIR\bin.
        SetOutPath "$INSTDIR\bin"
        File "${ARG_BUNDLE_BIN_DIR}\routehelm-service.exe"
        !ifdef RH_BUNDLE_SINGBOX
            !if "${RH_BUNDLE_SINGBOX}" == "1"
                File "${ARG_BUNDLE_BIN_DIR}\sing-box.exe"
                File "${ARG_BUNDLE_BIN_DIR}\wintun.dll"
                File "${ARG_BUNDLE_BIN_DIR}\THIRD_PARTY_SINGBOX_LICENSE.txt"
            !endif
        !else
            ; Backward-compatible fallback when RH_BUNDLE_SINGBOX is not explicitly passed:
            ; include sing-box sidecars only if sing-box.exe exists in ARG_BUNDLE_BIN_DIR.
            !if /FileExists "${ARG_BUNDLE_BIN_DIR}\sing-box.exe"
                File "${ARG_BUNDLE_BIN_DIR}\sing-box.exe"
                File "${ARG_BUNDLE_BIN_DIR}\wintun.dll"
                File "${ARG_BUNDLE_BIN_DIR}\THIRD_PARTY_SINGBOX_LICENSE.txt"
            !endif
        !endif
        SetOutPath $INSTDIR
    !endif

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.associateFiles
    !insertmacro wails.associateCustomProtocols
    
    !insertmacro wails.writeUninstaller
SectionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    ; Gracefully stop and uninstall RouteHelmService if registered (ignore non-zero if not installed)
    ${If} ${FileExists} "$INSTDIR\bin\routehelm-service.exe"
        DetailPrint "Stopping and removing RouteHelm Core Service (if installed)..."
        nsExec::ExecToLog '"$INSTDIR\bin\routehelm-service.exe" uninstall'
        Pop $0
    ${EndIf}

    ; Clear disposable WebView2 cache only (never touch user data!)
    RMDir /r "$LOCALAPPDATA\RouteHelm\webview2"
    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}"

    ; Remove ONLY installed application & sidecar binaries/uninstaller & shortcuts — NEVER run `RMDir /r $INSTDIR`,
    ; so user data inside `$INSTDIR\data\` (SQLite DB, Vault key, flows/, skills/, workspace/) is preserved!
    Delete "$INSTDIR\bin\sing-box.exe"
    Delete "$INSTDIR\bin\wintun.dll"
    Delete "$INSTDIR\bin\routehelm-service.exe"
    Delete "$INSTDIR\bin\THIRD_PARTY_SINGBOX_LICENSE.txt"
    Delete "$INSTDIR\bin\.bundle-manifest.json"
    RMDir "$INSTDIR\bin"
    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\uninstall.exe"
    RMDir "$INSTDIR"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.unassociateFiles
    !insertmacro wails.unassociateCustomProtocols

    !insertmacro wails.deleteUninstaller
SectionEnd
