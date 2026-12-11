; RouteHelm on-demand WebView2 Evergreen Runtime installer macro.
; Maintained outside wails_tools.nsh so `wails3 update build-assets` never overwrites it.
;
; Behavior guarantees:
;  1. Checks HKLM (machine) WebView2 Evergreen registry key (non-empty and != "0.0.0.0").
;     On per-user installs (WAILS_INSTALL_SCOPE=user or REQUEST_EXECUTION_LEVEL=user),
;     also falls back to HKCU; machine-wide admin installs check HKLM only so another
;     user on the machine is not left without WebView2 due to an admin's per-user copy.
;     When WebView2 is already installed, returns immediately with zero network access
;     or prompts (identical first-run behavior).
;  2. Only when WebView2 is missing, downloads the official Microsoft bootstrapper via
;     Windows PowerShell Invoke-WebRequest (honors WinINET/PAC system proxy, 15s timeout),
;     with a bounded curl.exe fallback (--retry 0 --connect-timeout 5 --max-time 8).
;  3. Mandatory Windows Authenticode signature verification (Status -eq 'Valid' AND
;     SignerCertificate.Subject -like '*CN=Microsoft Corporation*') BEFORE ExecWait;
;     invalid/tampered binaries are deleted immediately and installation aborts cleanly.

!macro routehelm.checkWebView2Installed outVar
    StrCpy ${outVar} ""
    SetRegView 64
    ReadRegStr ${outVar} HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
    ${If} ${outVar} == "0.0.0.0"
        StrCpy ${outVar} ""
    ${EndIf}
    ; Skip HKCU on machine/all-users (admin) installs so a per-user WebView2 copy
    ; under the installing admin's profile cannot mask a missing system-wide runtime.
    !if "${WAILS_INSTALL_SCOPE}" == "user"
        ${If} ${outVar} == ""
            ReadRegStr ${outVar} HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
            ${If} ${outVar} == "0.0.0.0"
                StrCpy ${outVar} ""
            ${EndIf}
        ${EndIf}
    !else if "${REQUEST_EXECUTION_LEVEL}" == "user"
        ${If} ${outVar} == ""
            ReadRegStr ${outVar} HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
            ${If} ${outVar} == "0.0.0.0"
                StrCpy ${outVar} ""
            ${EndIf}
        ${EndIf}
    !endif
!macroend

!macro routehelm.webview2runtime
    !ifndef WAILS_SKIP_WEBVIEW2
    !insertmacro routehelm.checkWebView2Installed $0
    ${If} $0 != ""
        Goto rh_wv2_ok
    ${EndIf}

    SetDetailsPrint both
    DetailPrint "Downloading: Microsoft Edge WebView2 Runtime bootstrapper..."
    SetDetailsPrint listonly

    InitPluginsDir
    CreateDirectory "$PLUGINSDIR\webview2bootstrapper"
    SetOutPath "$PLUGINSDIR\webview2bootstrapper"
    Delete "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe"

    ; 1. Primary: PowerShell Invoke-WebRequest (WinINET/PAC system-proxy-aware, bounded 15s timeout)
    nsExec::ExecToLog `"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "$$ErrorActionPreference='Stop'; $$ProgressPreference='SilentlyContinue'; try { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072 -bor 12288 } catch { [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor 3072 }; try { if ([Net.WebRequest]::DefaultWebProxy) { [Net.WebRequest]::DefaultWebProxy.Credentials = [Net.CredentialCache]::DefaultNetworkCredentials } } catch {}; Invoke-WebRequest -UseBasicParsing -TimeoutSec 15 -MaximumRedirection 5 -Uri 'https://go.microsoft.com/fwlink/p/?LinkId=2124703' -OutFile 'MicrosoftEdgeWebview2Setup.exe'"`
    Pop $1
    ${If} $1 == 0
        IfFileExists "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe" rh_wv2_verify 0
    ${EndIf}

    ; 2. Fallback: bounded curl.exe (no retry storm, <=8s total wall-clock cap)
    Delete "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe"
    nsExec::ExecToLog `"$SYSDIR\curl.exe" -fsSL --retry 0 --connect-timeout 5 --max-time 8 -o MicrosoftEdgeWebview2Setup.exe "https://go.microsoft.com/fwlink/p/?LinkId=2124703"`
    Pop $1
    ${If} $1 == 0
        IfFileExists "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe" rh_wv2_verify 0
    ${EndIf}
    Goto rh_wv2_dl_fail

    rh_wv2_verify:
        SetDetailsPrint both
        DetailPrint "Verifying: WebView2 bootstrapper Microsoft Authenticode signature..."
        SetDetailsPrint listonly

        ; 3. Mandatory Microsoft Authenticode signature check BEFORE ExecWait
        nsExec::ExecToLog `"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "$$ErrorActionPreference='Stop'; $$sig = Get-AuthenticodeSignature -LiteralPath 'MicrosoftEdgeWebview2Setup.exe'; if ($$null -eq $$sig -or $$sig.Status -ne 'Valid' -or $$null -eq $$sig.SignerCertificate -or $$sig.SignerCertificate.Subject -notlike '*CN=Microsoft Corporation*') { Write-Error ('Authenticode verification failed: Status=' + $$sig.Status + ' Subject=' + $$sig.SignerCertificate.Subject); exit 1 }"`
        Pop $1
        ${If} $1 != 0
            Delete "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe"
            SetDetailsPrint both
            DetailPrint "Error: WebView2 bootstrapper signature verification failed."
            IfSilent rh_wv2_sig_abort
            MessageBox MB_OK|MB_ICONSTOP "WebView2 bootstrapper Microsoft signature verification failed. Installation aborted for security."
        rh_wv2_sig_abort:
            SetErrorLevel 1603
            Abort
        ${EndIf}

        SetDetailsPrint both
        DetailPrint "Installing: Microsoft Edge WebView2 Runtime..."
        SetDetailsPrint listonly
        ExecWait '"$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe" /silent /install' $1
        Delete "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe"
        ${If} $1 != 0
            !insertmacro routehelm.checkWebView2Installed $0
            ${If} $0 == ""
                SetDetailsPrint both
                DetailPrint "Warning: WebView2 Runtime installer exited with code $1."
                IfSilent rh_wv2_done
                MessageBox MB_OK|MB_ICONEXCLAMATION "WebView2 Runtime installation returned an error ($1). Please install Microsoft Edge WebView2 Runtime manually if RouteHelm fails to launch."
            ${EndIf}
        ${EndIf}
        Goto rh_wv2_done

    rh_wv2_dl_fail:
        Delete "$PLUGINSDIR\webview2bootstrapper\MicrosoftEdgeWebview2Setup.exe"
        SetDetailsPrint both
        DetailPrint "Warning: Failed to download WebView2 Runtime bootstrapper ($1)."
        IfSilent rh_wv2_done
        MessageBox MB_OK|MB_ICONEXCLAMATION "Could not download the Microsoft Edge WebView2 Runtime bootstrapper. RouteHelm will finish installing; please install WebView2 Runtime manually if needed."

    rh_wv2_done:
        SetDetailsPrint both
    rh_wv2_ok:
    !endif
!macroend
