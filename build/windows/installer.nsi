; terminal-fly Windows installer (NSIS 3.x, per-machine / admin).
;
; Keep this file ASCII-only: CI compiles it with the ACP code page, and
; non-ASCII string literals (for example on the Finish page) become garbled.
; UI strings come from the built-in MUI language files via MUI_LANGUAGE.
;
; Same model as db-fly: request admin rights, install under Program Files,
; register in HKLM, and grant the installing user Modify permission on the
; install directory so the Wails updater can replace the exe silently.
; User data in ~/.terminal-fly is never removed on uninstall.
;
; Relative paths are based on build/windows because build/gui.ps1 pushes to
; this directory before calling makensis.

!define MUI_ICON "${__FILEDIR__}\icon.ico"
!define MUI_UNICON "${__FILEDIR__}\icon.ico"

!include "MUI2.nsh"
!include "FileFunc.nsh"

!ifndef APP_VERSION
  !define APP_VERSION "dev"
!endif
!ifndef APP_VERSION_NUM
  !define APP_VERSION_NUM "0.0.0.0"
!endif

!define APP_NAME "terminal-fly"
!define APP_EXE "terminal-fly-gui.exe"
!define APP_PUBLISHER "terminal-fly"
!define APP_ID "terminal-fly"
!define APP_REG_KEY "Software\${APP_ID}"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_ID}"

Name "${APP_NAME}"
OutFile "..\..\dist\terminal-fly-setup-windows-amd64.exe"
InstallDir "$PROGRAMFILES64\${APP_NAME}"
InstallDirRegKey HKLM "${APP_REG_KEY}" "InstallDir"
RequestExecutionLevel admin
Unicode true
SetCompressor /SOLID lzma

VIProductVersion "${APP_VERSION_NUM}"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey "FileDescription" "${APP_NAME} SSH Client"
VIAddVersionKey "LegalCopyright" "MIT License"

Function .onInit
  ; Keep HKLM lookups out of the 32-bit registry redirect on 64-bit Windows.
  SetRegView 64
FunctionEnd

!define MUI_ABORTWARNING
; The installer runs elevated. Do not launch the app directly from the
; elevated process; hand it to explorer.exe so it runs with the normal user
; token. Use MUI_FINISHPAGE_RUN_FUNCTION instead of
; MUI_FINISHPAGE_RUN_PARAMETERS: MUI would split the quoted path into two
; Exec arguments and NSIS fails with "Exec expects 1 parameters, got 2".
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION RunTerminalFly

Function RunTerminalFly
  ; Exec takes one complete command line, so wrap the whole string in single
  ; quotes and keep the exe path double-quoted for Program Files spaces.
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\${APP_EXE}"'
FunctionEnd

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

Section "Install"
  SetOutPath "$INSTDIR"
  File "..\..\dist\${APP_EXE}"
  File "..\..\logo.png"

  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
  CreateDirectory "$SMPROGRAMS\${APP_NAME}"
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\${APP_EXE}" 0
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\Uninstall.lnk" "$INSTDIR\uninstall.exe"

  ; Let the installing user update in place without a UAC prompt on every
  ; launch. Program Files stays per-machine; only this app folder is granted.
  ReadEnvStr $0 USERDOMAIN
  ReadEnvStr $1 USERNAME
  nsExec::ExecToLog 'icacls "$INSTDIR" /grant "$0\$1:(OI)(CI)M" /T'

  ; Register install location and Add/Remove Programs entry.
  SetRegView 64
  WriteRegStr HKLM "${APP_REG_KEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKLM "${UNINST_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE}"
  WriteRegStr HKLM "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINST_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoRepair" 1

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKLM "${UNINST_KEY}" "EstimatedSize" "$0"
SectionEnd

Section "Uninstall"
  SetRegView 64
  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\logo.png"
  Delete "$INSTDIR\uninstall.exe"
  RMDir /r "$INSTDIR"

  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\Uninstall.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"

  DeleteRegKey HKLM "${APP_REG_KEY}"
  DeleteRegKey HKLM "${UNINST_KEY}"
SectionEnd
