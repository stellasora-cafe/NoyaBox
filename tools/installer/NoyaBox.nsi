; Build with tools/installer/build.ps1. No plugin beyond a standard NSIS 3 installation.
Unicode true
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID lzma
SetCompressorDictSize 16
SetDatablockOptimize on
AllowSkipFiles off
ShowInstDetails nevershow
ShowUninstDetails nevershow
Name "尘沙工具箱"
Caption "安装尘沙工具箱  ·  ${VERSION}"
UninstallCaption "卸载尘沙工具箱"
BrandingText "星塔咖啡厅  /  NoyaBox"
OutFile "${OUTPUT}"
VIProductVersion "${FILEVERSION}"
VIFileVersion "${FILEVERSION}"
VIAddVersionKey /LANG=2052 "CompanyName" "星塔咖啡厅"
VIAddVersionKey /LANG=2052 "ProductName" "尘沙工具箱 NoyaBox"
VIAddVersionKey /LANG=2052 "FileDescription" "尘沙工具箱安装程序"
VIAddVersionKey /LANG=2052 "ProductVersion" "${FILEVERSION}"
VIAddVersionKey /LANG=2052 "FileVersion" "${FILEVERSION}"
VIAddVersionKey /LANG=2052 "InternalName" "NoyaBox-Setup"
VIAddVersionKey /LANG=2052 "OriginalFilename" "NoyaBox-Setup-${VERSION}.exe"
VIAddVersionKey /LANG=2052 "LegalCopyright" "© 星塔咖啡厅"

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"
!include "x64.nsh"

!ifdef SMOKE_ROOT
  !ifndef SMOKE_ID
    !error "Missing smoke test id"
  !endif
  !define REGKEY "Software\NoyaBoxInstallerTests\${SMOKE_ID}"
  !define DESK "${SMOKE_ROOT}\Desktop"
  !define MENU "${SMOKE_ROOT}\Programs"
  InstallDir "${SMOKE_ROOT}\安装 目录"
  SilentInstall silent
  SilentUnInstall silent
!else
  !define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\NoyaBox"
  !define DESK "$DESKTOP"
  !define MENU "$SMPROGRAMS"
  InstallDir "$LOCALAPPDATA\Programs\NoyaBox"
!endif
!define APP "NoyaBox.exe"
!define LINK "尘沙工具箱.lnk"
!define UNINSTALL "Uninstall.exe"

!define MUI_ICON "${ASSETS}\NoyaBox.ico"
!define MUI_UNICON "${ASSETS}\NoyaBox.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "${ASSETS}\side.bmp"
!define MUI_UNWELCOMEFINISHPAGE_BITMAP "${ASSETS}\side.bmp"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_RIGHT
!define MUI_HEADERIMAGE_BITMAP "${ASSETS}\header.bmp"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_WELCOMEPAGE_TITLE "欢迎使用尘沙工具箱"
!define MUI_WELCOMEPAGE_TEXT "从这里出发，管理《星塔旅人》的游戏版本、招募记录和旅人档案。$\r$\n$\r$\n安装仅对当前用户生效。更新时会保留你的设置和档案。"
!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipUpgradeDirectory
!define MUI_DIRECTORYPAGE_TEXT_TOP "请选择安装位置。设置和游戏档案单独保存在你的用户目录中。"
!insertmacro MUI_PAGE_DIRECTORY
!define MUI_PAGE_HEADER_TEXT "安装选项"
!define MUI_PAGE_HEADER_SUBTEXT "你可以从开始菜单打开尘沙工具箱。"
!define MUI_COMPONENTSPAGE_TEXT_TOP "选择是否同时在桌面创建快捷方式。"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "尘沙工具箱已安装"
!define MUI_FINISHPAGE_TEXT "你可以随时从开始菜单打开尘沙工具箱。"
!ifndef SMOKE_ROOT
  !define MUI_FINISHPAGE_RUN "$INSTDIR\${APP}"
  !define MUI_FINISHPAGE_RUN_NOTCHECKED
  !define MUI_FINISHPAGE_RUN_TEXT "启动尘沙工具箱"
!endif
!insertmacro MUI_PAGE_FINISH

!define MUI_UNCONFIRMPAGE_TEXT_TOP "将卸载尘沙工具箱，并移除安装时创建的快捷方式。$\r$\n$\r$\n已安装的游戏、设置、备份和旅人档案都会保留。"
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"

Var Previous
Var DesktopOwned
Var MenuOwned

; Never stop the tray process. An open executable cannot be opened for writing.
!macro CheckWritable FILE
  ${If} ${FileExists} "$INSTDIR\${FILE}"
    ${Do}
      ClearErrors
      FileOpen $0 "$INSTDIR\${FILE}" a
      ${IfNot} ${Errors}
        FileClose $0
        ${ExitDo}
      ${EndIf}
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "请先从系统托盘退出尘沙工具箱，再点击「重试」。$\r$\n如果已退出，请检查安装目录的写入权限。" /SD IDCANCEL IDRETRY +3
      SetErrorLevel 32
      Quit
    ${Loop}
  ${EndIf}
!macroend

; Only claim a shortcut when this installer created it in a vacant location.
!macro MakeShortcut ROOT OWNED ENTRY
  ${If} ${OWNED} == 1
  ${OrIfNot} ${FileExists} "${ROOT}\${LINK}"
    ClearErrors
    CreateShortcut "${ROOT}\${LINK}" "$INSTDIR\${APP}" "" "$INSTDIR\${APP}" 0 SW_SHOWNORMAL "" "尘沙工具箱 NoyaBox"
    ${IfNot} ${Errors}
      WriteRegDWORD HKCU "${REGKEY}" "${ENTRY}" 1
    ${EndIf}
  ${EndIf}
!macroend

Section "尘沙工具箱与开始菜单快捷方式" Core
  SectionIn RO
  !ifdef SMOKE_ROOT
    ; Force the isolated location even when /D= was supplied to the test binary.
    StrCpy $INSTDIR "${SMOKE_ROOT}\安装 目录"
    CreateDirectory "${DESK}"
    CreateDirectory "${MENU}"
  !endif
  ${If} $Previous != ""
    StrCpy $INSTDIR "$Previous"
    !insertmacro CheckWritable "${APP}"
    !insertmacro CheckWritable "${UNINSTALL}"
  ${Else}
    ${If} ${FileExists} "$INSTDIR\${APP}"
    ${OrIf} ${FileExists} "$INSTDIR\${UNINSTALL}"
      MessageBox MB_OK|MB_ICONEXCLAMATION "此目录已包含同名文件，请选择其他安装位置。" /SD IDOK
      SetErrorLevel 80
      Quit
    ${EndIf}
  ${EndIf}

  SetOutPath "$INSTDIR"
  ; Extract before replacing the working copy. A failed write leaves the old EXE usable.
  ClearErrors
  GetTempFileName $1 "$INSTDIR"
  IfErrors failed
  File "/oname=$1" "${PAYLOAD}"
  System::Call 'kernel32::MoveFileExW(w r1, w "$INSTDIR\${APP}", i 1)i.r0'
  ${If} $0 == 0
    Delete "$1"
    Goto failed
  ${EndIf}
  ClearErrors
  WriteUninstaller "$INSTDIR\${UNINSTALL}"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "尘沙工具箱 NoyaBox"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "Publisher" "星塔咖啡厅"
  WriteRegStr HKCU "${REGKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${REGKEY}" "DisplayIcon" '"$INSTDIR\${APP}",0'
  WriteRegStr HKCU "${REGKEY}" "URLInfoAbout" "https://www.stellasora.cafe/noyabox/"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\${UNINSTALL}"'
  WriteRegStr HKCU "${REGKEY}" "QuietUninstallString" '"$INSTDIR\${UNINSTALL}" /S'
  WriteRegDWORD HKCU "${REGKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${REGKEY}" "NoRepair" 1
  IfErrors failed
  !insertmacro MakeShortcut "${MENU}" $MenuOwned "StartMenuShortcut"
  Goto done
  failed:
    MessageBox MB_OK|MB_ICONSTOP "无法完成安装。请检查磁盘空间、文件占用情况和目录权限。" /SD IDOK
    SetErrorLevel 1
    Quit
  done:
SectionEnd

Section /o "创建桌面快捷方式" DesktopLink
  !insertmacro MakeShortcut "${DESK}" $DesktopOwned "DesktopShortcut"
SectionEnd

Section -Finish
  ${IfNot} ${SectionIsSelected} ${DesktopLink}
  ${AndIf} $DesktopOwned == 1
    Delete "${DESK}\${LINK}"
    DeleteRegValue HKCU "${REGKEY}" "DesktopShortcut"
  ${EndIf}
SectionEnd

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "尘沙工具箱需要支持 x64 应用的 64 位 Windows。" /SD IDOK
    SetErrorLevel 1633
    Quit
  ${EndIf}
  SetShellVarContext current
  SetRegView 64
  ReadRegStr $Previous HKCU "${REGKEY}" "InstallLocation"
  !ifdef SMOKE_ROOT
    ${If} $Previous != ""
    ${AndIf} $Previous != "${SMOKE_ROOT}\安装 目录"
      SetErrorLevel 87
      Quit
    ${EndIf}
    !insertmacro SelectSection ${DesktopLink}
  !endif
  ${If} $Previous != ""
    StrCpy $INSTDIR "$Previous"
    ReadRegDWORD $MenuOwned HKCU "${REGKEY}" "StartMenuShortcut"
    ReadRegDWORD $DesktopOwned HKCU "${REGKEY}" "DesktopShortcut"
    ${If} $DesktopOwned == 1
      !insertmacro SelectSection ${DesktopLink}
    ${EndIf}
  ${EndIf}
FunctionEnd

Function SkipUpgradeDirectory
  ${If} $Previous != ""
    Abort
  ${EndIf}
FunctionEnd

Function un.onInit
  SetShellVarContext current
  SetRegView 64
  ReadRegStr $Previous HKCU "${REGKEY}" "InstallLocation"
  !ifdef SMOKE_ROOT
    ${If} $INSTDIR != "${SMOKE_ROOT}\安装 目录"
      SetErrorLevel 87
      Quit
    ${EndIf}
  !endif
  ${If} $Previous == ""
  ${OrIf} $Previous != $INSTDIR
    MessageBox MB_OK|MB_ICONSTOP "安装信息与当前目录不一致，请从系统的「已安装的应用」中卸载。" /SD IDOK
    SetErrorLevel 87
    Quit
  ${EndIf}
FunctionEnd

Section "Uninstall"
  !insertmacro CheckWritable "${APP}"
  ClearErrors
  Delete "$INSTDIR\${APP}"
  ${If} ${Errors}
    MessageBox MB_OK|MB_ICONSTOP "无法移除程序文件，请检查安装目录的写入权限。" /SD IDOK
    SetErrorLevel 1
    Quit
  ${EndIf}
  ReadRegDWORD $MenuOwned HKCU "${REGKEY}" "StartMenuShortcut"
  ReadRegDWORD $DesktopOwned HKCU "${REGKEY}" "DesktopShortcut"
  ${If} $MenuOwned == 1
    Delete "${MENU}\${LINK}"
  ${EndIf}
  ${If} $DesktopOwned == 1
    Delete "${DESK}\${LINK}"
  ${EndIf}
  Delete "$INSTDIR\${UNINSTALL}"
  DeleteRegKey HKCU "${REGKEY}"
  RMDir "$INSTDIR"
SectionEnd
