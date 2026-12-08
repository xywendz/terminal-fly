; terminal-fly Windows installer (NSIS 3.x, per-machine / admin).
;
; 与 db-fly 的打包方式一致：安装包请求管理员权限，默认安装到 Program Files，
; 卸载信息写 HKLM。安装目录授予“安装用户”Modify 权限，让 Wails 更新器可以在
; 后续静默替换 terminal-fly-gui.exe，而不必每次启动都弹 UAC。
; 用户数据仍在 ~/.terminal-fly，卸载时不删除。
;
; build/gui.ps1 会先 Push-Location 到本脚本所在目录再调用 makensis，
; 因此这里的相对路径一律以 build/windows 为基准：
;   ..\..\dist\terminal-fly-gui.exe   -> 仓库根目录的 dist/
;   ..\..\logo.png                    -> 仓库根目录的 logo.png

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
VIAddVersionKey "FileDescription" "${APP_NAME} SSH 客户端安装程序"
VIAddVersionKey "LegalCopyright" "MIT License"

Function .onInit
  ; 避免 64 位 Windows 上 HKLM 写入被重定向到 32 位注册表视图。
  SetRegView 64
FunctionEnd

!define MUI_ABORTWARNING
; 安装包以管理员身份运行，若直接 Exec 主程序会继承高权限。
; 交给已存在的 explorer.exe 启动，确保应用本身以普通用户权限运行。
; 不用 MUI_FINISHPAGE_RUN_PARAMETERS：MUI 会把带引号的参数拼成多条
; Exec 参数，NSIS 报 "Exec expects 1 parameters, got 2"。
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION RunTerminalFly
!define MUI_FINISHPAGE_RUN_TEXT "运行 ${APP_NAME}（普通权限）"

Function RunTerminalFly
  ; Exec 只接受一个完整命令行参数，这里用单引号包住整条命令。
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
  CreateShortcut "$SMPROGRAMS\${APP_NAME}\卸载.lnk" "$INSTDIR\uninstall.exe"

  ; 允许安装用户原地更新 Program Files 下的 exe；仅授予本应用目录。
  ReadEnvStr $0 USERDOMAIN
  ReadEnvStr $1 USERNAME
  nsExec::ExecToLog 'icacls "$INSTDIR" /grant "$0\$1:(OI)(CI)M" /T'

  ; 注册安装位置与“应用和功能”条目。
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
  Delete "$SMPROGRAMS\${APP_NAME}\卸载.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"

  DeleteRegKey HKLM "${APP_REG_KEY}"
  DeleteRegKey HKLM "${UNINST_KEY}"
SectionEnd
