; One small window: two choices the first time, and none for an update. This
; builds on Tauri's own NSIS template, which reads this file first, and goes
; through its unattended mode, where all of its own pages are skipped.
;
;   /S       without a window, as before
;   /D=path  another directory, as the last argument

!define DWMWA_DARK 20
!define DWMWA_CORNERS 33
!define DWMWA_BORDER 34
!define DWMWA_CAPTION 35

; The icon's own black, so that its tile does not show.
!define COLOR_BACK 171619
!define COLOR_TEXT D2D0D9
; For Windows itself, which wants blue first.
!define BGR_BACK 0x191617
!define BGR_BAR 0xF9F6F7
!define BGR_TRACK 0x322E30
!define BGR_BORDER 0x3E383A

!define MUI_CUSTOMFUNCTION_GUIINIT Worky.Window
!define MUI_CUSTOMFUNCTION_UNGUIINIT un.Worky.Window

; Set when somebody opened the installer, rather than an update or a script.
Var OneClick
Var Scale
Var Status
; The choices, and their boxes.
Var Shortcut
Var OpenAfter
Var ShortcutBox
Var OpenBox

${UnStrLoc}

Page custom Worky.Choices Worky.Chosen

; The first section, so it runs before anything is written.
Section "-Prepare"
  Call Worky.Prepare
SectionEnd

; A size as it is on this screen.
!macro Scaled OUT SIZE
  IntOp ${OUT} ${SIZE} * $Scale
  IntOp ${OUT} ${OUT} / 96
!macroend

!macro Font OUT
  !insertmacro Scaled $4 -14
  System::Call 'gdi32::CreateFontW(i r4, i 0, i 0, i 0, i 400, i 0, i 0, i 0, i 1, i 0, i 0, i 5, i 0, w "Segoe UI") p .s'
  Pop ${OUT}
!macroend

; A box to tick and its text. Windows writes a box's own text in black, so that
; is cut off, for screen readers only, and a label stands beside it.
!macro Choice BOX TEXT TOP CLICK STATE
  !insertmacro Scaled $2 82
  !insertmacro Scaled $3 ${TOP}
  !insertmacro Scaled $4 14
  !insertmacro Scaled $5 22
  nsDialogs::CreateControl BUTTON 0x50010003 0 $2 $3 $4 $5 "${TEXT}"
  Pop ${BOX}
  System::Call 'uxtheme::SetWindowTheme(p ${BOX}, w "DarkMode_Explorer", p 0)'
  SetCtlColors ${BOX} "" ${COLOR_BACK}
  SendMessage ${BOX} ${BM_SETCHECK} ${STATE} 0
  !insertmacro Scaled $2 104
  !insertmacro Scaled $4 170
  nsDialogs::CreateControl STATIC 0x50000300 0 $2 $3 $4 $5 "${TEXT}"
  Pop $0
  SendMessage $0 ${WM_SETFONT} $R1 1
  SetCtlColors $0 ${COLOR_TEXT} ${COLOR_BACK}
  ${NSD_OnClick} $0 ${CLICK}
!macroend

; workyd outlives the app's window, so its file can be in use. Windows lets it
; be moved aside, and its sessions go on undisturbed. One without sessions is
; ended, so that the new one takes its place at once. That goes for one that was
; moved aside earlier as well.
!macro FreeDaemon UN END_SESSIONS
  StrCpy $R8 0
  Delete "$TEMP\workyd-old-*.exe"
  Delete "$INSTDIR\workyd-old-*.exe"
  ${IfThen} ${FileExists} "$TEMP\workyd-old-*.exe" ${|} StrCpy $R8 1 ${|}
  ${IfThen} ${FileExists} "$INSTDIR\workyd-old-*.exe" ${|} StrCpy $R8 1 ${|}
  ${If} ${FileExists} "$INSTDIR\workyd.exe"
    ClearErrors
    FileOpen $0 "$INSTDIR\workyd.exe" a
    ${If} ${Errors}
      StrCpy $R8 1
    ${Else}
      FileClose $0
    ${EndIf}
    ${If} $R8 = 1
      nsExec::ExecToStack '"$INSTDIR\workyd.exe" status'
      Pop $0
      Pop $1
      ${${UN}StrLoc} $0 $1 "sessions  0 running" ">"
      ${If} $0 != ""
      ${OrIf} ${END_SESSIONS} = 1
        nsExec::Exec '"$INSTDIR\workyd.exe" stop'
        Pop $0
        Sleep 200
        Delete "$TEMP\workyd-old-*.exe"
        Delete "$INSTDIR\workyd-old-*.exe"
      ${EndIf}
      ClearErrors
      Delete "$INSTDIR\workyd.exe"
      ${If} ${Errors}
        System::Call "kernel32::GetTickCount() i .r0"
        Rename "$INSTDIR\workyd.exe" "$TEMP\workyd-old-$0.exe"
        ; To another drive Windows only copies a program that runs.
        ${If} ${FileExists} "$INSTDIR\workyd.exe"
          Rename "$INSTDIR\workyd.exe" "$INSTDIR\workyd-old-$0.exe"
        ${EndIf}
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ClearErrors
!macroend

!macro NSIS_HOOK_PREINSTALL
  ; The template puts a shortcut on the desktop only in its unattended mode.
  ${IfThen} $OneClick$Shortcut == "10" ${|} StrCpy $PassiveMode 0 ${|}
  !insertmacro FreeDaemon "" 0
!macroend

!macro NSIS_HOOK_POSTINSTALL
  ; Without this the uninstaller asks for a language.
  WriteRegStr HKCU "${MANUPRODUCTKEY}" "Installer Language" $LANGUAGE
  ${If} $OneClick = 1
    StrCpy $PassiveMode 1
    ${If} $OpenAfter = 1
      Call RunMainBinary
      ; Stay until the app is there, so that nothing seems to have failed.
      ${For} $R9 1 80
        FindWindow $0 "" "${PRODUCTNAME}"
        ${If} $0 <> 0
          System::Call "user32::IsWindowVisible(p r0) i .r1"
          ${IfThen} $1 <> 0 ${|} ${Break} ${|}
        ${EndIf}
        Sleep 100
      ${Next}
    ${Else}
      SendMessage $Status ${WM_SETTEXT} 0 "STR:$(worky_installed)"
      Sleep 1500
    ${EndIf}
  ${EndIf}
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  ${If} $UpdateMode = 1
    !insertmacro FreeDaemon "Un" 0
  ${Else}
    !insertmacro FreeDaemon "Un" 1
  ${EndIf}
  Call un.Worky.Bar
!macroend

; What uses the template's variables and languages has to come after them. This
; is the last thing the template inserts before its own functions. It is only
; for the question about the language, which is gone.
!macroundef MUI_RESERVEFILE_LANGDLL
!macro MUI_RESERVEFILE_LANGDLL
  LangString worky_installing ${LANG_ENGLISH} "Installing Worky"
  LangString worky_installing ${LANG_KOREAN} "Worky 설치 중"
  LangString worky_installed ${LANG_ENGLISH} "Worky is installed"
  LangString worky_installed ${LANG_KOREAN} "Worky를 설치했습니다"
  LangString worky_install ${LANG_ENGLISH} "Install"
  LangString worky_install ${LANG_KOREAN} "설치"
  LangString worky_shortcut ${LANG_ENGLISH} "Desktop shortcut"
  LangString worky_shortcut ${LANG_KOREAN} "바탕화면 바로가기"
  LangString worky_open_after ${LANG_ENGLISH} "Open when installed"
  LangString worky_open_after ${LANG_KOREAN} "설치 후 바로 실행"
  LangString worky_removing ${LANG_ENGLISH} "Removing Worky"
  LangString worky_removing ${LANG_KOREAN} "Worky 제거 중"
  LangString worky_webview ${LANG_ENGLISH} "Getting WebView2 from Microsoft"
  LangString worky_webview ${LANG_KOREAN} "Microsoft WebView2 받는 중"
  LangString worky_open ${LANG_ENGLISH} "Worky is open. Close it, then try again."
  LangString worky_open ${LANG_KOREAN} "Worky가 열려 있습니다. 닫은 뒤 다시 시도하세요."
  LangString worky_folder ${LANG_ENGLISH} "This folder can't be written to:"
  LangString worky_folder ${LANG_KOREAN} "이 폴더에 쓸 수 없습니다."
  LangString worky_no_webview ${LANG_ENGLISH} "WebView2, which shows Worky's window, couldn't be installed. Check the network."
  LangString worky_no_webview ${LANG_KOREAN} "Worky 화면을 표시하는 WebView2를 설치하지 못했습니다. 네트워크를 확인하세요."
  LangString worky_remove ${LANG_ENGLISH} "Remove Worky?$\n$\nTerminals and agents that still run on this computer end with it. Your projects stay as they are."
  LangString worky_remove ${LANG_KOREAN} "Worky를 제거할까요?$\n$\n이 컴퓨터에서 실행 중인 터미널과 에이전트도 함께 종료됩니다. 프로젝트는 그대로 남습니다."

  !insertmacro WorkyWindow "" "$(worky_installing)"
  !insertmacro WorkyWindow "un." "$(worky_removing)"

  Function Worky.Choices
    ${If} $OneClick <> 1
    ${OrIf} $UpdateMode = 1
      Abort
    ${EndIf}
    ShowWindow $Status ${SW_HIDE}
    nsDialogs::Create 1018
    Pop $R0
    !insertmacro Scaled $3 124
    !insertmacro Scaled $5 300
    !insertmacro Scaled $6 144
    System::Call "user32::SetWindowPos(p $R0, p 0, i 0, i r3, i r5, i r6, i 0x4)"
    SetCtlColors $R0 "" ${COLOR_BACK}
    !insertmacro Font $R1

    !insertmacro Choice $ShortcutBox $(worky_shortcut) 4 Worky.ClickShortcut $Shortcut
    !insertmacro Choice $OpenBox $(worky_open_after) 32 Worky.ClickOpen $OpenAfter

    !insertmacro Scaled $2 70
    !insertmacro Scaled $3 78
    !insertmacro Scaled $4 160
    !insertmacro Scaled $5 34
    nsDialogs::CreateControl BUTTON 0x50010000 0 $2 $3 $4 $5 "$(worky_install)"
    Pop $0
    SendMessage $0 ${WM_SETFONT} $R1 1
    SetCtlColors $0 "" ${COLOR_BACK}
    ${NSD_OnClick} $0 Worky.ClickInstall
    nsDialogs::Show
  FunctionEnd

  Function Worky.ClickShortcut
    Pop $0
    SendMessage $ShortcutBox ${BM_CLICK} 0 0
  FunctionEnd

  Function Worky.ClickOpen
    Pop $0
    SendMessage $OpenBox ${BM_CLICK} 0 0
  FunctionEnd

  Function Worky.ClickInstall
    Pop $0
    SendMessage $HWNDPARENT ${WM_COMMAND} 1 0
  FunctionEnd

  Function Worky.Chosen
    ${NSD_GetState} $ShortcutBox $Shortcut
    ${NSD_GetState} $OpenBox $OpenAfter
    ShowWindow $Status ${SW_SHOW}
  FunctionEnd

  Function Worky.WebView
    StrCpy $4 ""
    ${If} ${RunningX64}
      ReadRegStr $4 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\${WEBVIEW2APPGUID}" "pv"
    ${Else}
      ReadRegStr $4 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WEBVIEW2APPGUID}" "pv"
    ${EndIf}
    ${IfThen} $4 == "" ${|} ReadRegStr $4 HKCU "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WEBVIEW2APPGUID}" "pv" ${|}
  FunctionEnd

  ; What can go wrong is asked for here, where it can still be said. The window
  ; has no room for an error, and the template would only stop.
  Function Worky.Prepare
    ${If} ${Silent}
      Return
    ${EndIf}
    Call Worky.Bar

    StrCpy $R9 0
    ${Do}
      ClearErrors
      ${If} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe"
        FileOpen $0 "$INSTDIR\${MAINBINARYNAME}.exe" a
      ${Else}
        CreateDirectory "$INSTDIR"
        FileOpen $0 "$INSTDIR\worky-setup.tmp" w
      ${EndIf}
      ${IfNot} ${Errors}
        FileClose $0
        Delete "$INSTDIR\worky-setup.tmp"
        ${Break}
      ${EndIf}
      ; For an update the app starts this and then ends, which takes a moment.
      ${If} $OneClick <> 1
      ${AndIf} $R9 < 50
        IntOp $R9 $R9 + 1
        Sleep 200
        ${Continue}
      ${EndIf}
      StrCpy $1 "$(worky_folder)$\n$INSTDIR"
      ${IfThen} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe" ${|} StrCpy $1 "$(worky_open)" ${|}
      MessageBox MB_RETRYCANCEL|MB_ICONINFORMATION "$1" IDRETRY +2
      Quit
    ${Loop}

    ${Do}
      Call Worky.WebView
      ${IfThen} $4 != "" ${|} ${Break} ${|}
      SendMessage $Status ${WM_SETTEXT} 0 "STR:$(worky_webview)"
      Delete "$TEMP\MicrosoftEdgeWebview2Setup.exe"
      NSISdl::download_quiet "https://go.microsoft.com/fwlink/p/?LinkId=2124703" "$TEMP\MicrosoftEdgeWebview2Setup.exe"
      Pop $0
      ${If} $0 == "success"
        ExecWait '"$TEMP\MicrosoftEdgeWebview2Setup.exe" /silent /install' $1
        Delete "$TEMP\MicrosoftEdgeWebview2Setup.exe"
      ${EndIf}
      Call Worky.WebView
      ${IfThen} $4 != "" ${|} ${Break} ${|}
      MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(worky_no_webview)" IDRETRY +2
      Quit
    ${Loop}
    SendMessage $Status ${WM_SETTEXT} 0 "STR:$(worky_installing)"
  FunctionEnd
!macroend

!macro WorkyWindow UN TEXT
  Function ${UN}Worky.Window
    !if "${UN}" == ""
      ${If} $PassiveMode <> 1
        StrCpy $OneClick 1
        StrCpy $PassiveMode 1
        StrCpy $Shortcut 1
        StrCpy $OpenAfter 1
        ; Over an earlier version, the shortcuts stay as the user has them.
        ReadRegStr $0 HKCU "${UNINSTKEY}" "UninstallString"
        ${IfThen} $0 != "" ${|} StrCpy $UpdateMode 1 ${|}
      ${EndIf}
    !else
      ${If} $PassiveMode <> 1
        MessageBox MB_OKCANCEL|MB_ICONQUESTION "$(worky_remove)" IDOK +2
        Quit
        ; The template would end an open Worky, and what is not saved with it.
        ${DoWhile} ${FileExists} "$INSTDIR\${MAINBINARYNAME}.exe"
          ClearErrors
          FileOpen $0 "$INSTDIR\${MAINBINARYNAME}.exe" a
          ${IfNot} ${Errors}
            FileClose $0
            ${Break}
          ${EndIf}
          MessageBox MB_RETRYCANCEL|MB_ICONINFORMATION "$(worky_open)" IDRETRY +2
          Quit
        ${Loop}
        StrCpy $PassiveMode 1
      ${EndIf}
    !endif

    System::Call "user32::GetDpiForWindow(p $HWNDPARENT) i .s"
    Pop $Scale
    ${IfNot} $Scale > 0 ; before Windows 10 1607
      System::Call "user32::GetDC(p 0) p .r0"
      System::Call "gdi32::GetDeviceCaps(p r0, i 88) i .s"
      Pop $Scale
      System::Call "user32::ReleaseDC(p 0, p r0)"
    ${EndIf}

    ; The parts of the usual window go out of sight. NSIS still needs them.
    System::Call "user32::GetWindow(p $HWNDPARENT, i 5) p .r0"
    ${DoWhile} $0 <> 0
      System::Call "user32::SetWindowPos(p r0, p 0, i -20000, i -20000, i 0, i 0, i 0x15)"
      System::Call "user32::GetWindow(p r0, i 2) p .r0"
    ${Loop}

    ; A small window in the middle of the screen, with nothing but a cross in
    ; its title bar.
    System::Call "user32::SetWindowLongW(p $HWNDPARENT, i -16, i 0x82C80000)"
    !insertmacro Scaled $5 300
    !insertmacro Scaled $6 268
    System::Call "user32::SetWindowPos(p $HWNDPARENT, p 0, i 0, i 0, i r5, i r6, i 0x36)"
    System::Call "*(i, i, i, i) p .r1"
    System::Call "user32::GetClientRect(p $HWNDPARENT, p r1)"
    System::Call "*$1(i, i, i .r8, i .r9)"
    IntOp $8 $5 - $8
    IntOp $8 $8 + $5
    IntOp $9 $6 - $9
    IntOp $9 $9 + $6
    System::Call "user32::SystemParametersInfoW(i 48, i 0, p r1, i 0)"
    System::Call "*$1(i .r2, i .r3, i .r4, i .r7)"
    System::Free $1
    IntOp $2 $2 + $4
    IntOp $2 $2 - $8
    IntOp $2 $2 / 2
    IntOp $3 $3 + $7
    IntOp $3 $3 - $9
    IntOp $3 $3 / 2
    System::Call "user32::SetWindowPos(p $HWNDPARENT, p 0, i r2, i r3, i r8, i r9, i 0x24)"
    SetCtlColors $HWNDPARENT "" ${COLOR_BACK}
    System::Call "*(i 3, i 3) p .r1"
    System::Call "uxtheme::SetWindowThemeAttribute(p $HWNDPARENT, i 1, p r1, i 8)"
    System::Free $1
    ; The colours and the corners are for Windows 11. Others leave them out.
    System::Call "dwmapi::DwmSetWindowAttribute(p $HWNDPARENT, i ${DWMWA_DARK}, *i 1, i 4)"
    System::Call "dwmapi::DwmSetWindowAttribute(p $HWNDPARENT, i ${DWMWA_CORNERS}, *i 2, i 4)"
    System::Call "dwmapi::DwmSetWindowAttribute(p $HWNDPARENT, i ${DWMWA_CAPTION}, *i ${BGR_BACK}, i 4)"
    System::Call "dwmapi::DwmSetWindowAttribute(p $HWNDPARENT, i ${DWMWA_BORDER}, *i ${BGR_BORDER}, i 4)"

    ; The icon this program carries, 72 wide.
    !insertmacro Scaled $2 114
    !insertmacro Scaled $3 32
    !insertmacro Scaled $4 72
    System::Call "kernel32::GetModuleHandleW(p 0) p .r0"
    System::Call 'user32::CreateWindowExW(i 0, w "STATIC", w "", i 0x50000043, i r2, i r3, i r4, i r4, p $HWNDPARENT, p 0, p r0, p 0) p .r1'
    System::Call "comctl32::LoadIconWithScaleDown(p r0, p 103, i r4, i r4, *p .r6)"
    SendMessage $1 0x172 1 $6
    SetCtlColors $1 "" ${COLOR_BACK}

    !insertmacro Scaled $3 132
    !insertmacro Scaled $4 24
    System::Call 'user32::CreateWindowExW(i 0, w "STATIC", w "${TEXT}", i 0x50000201, i 0, i r3, i r5, i r4, p $HWNDPARENT, p 0, p r0, p 0) p .s'
    Pop $Status
    !insertmacro Font $1
    SendMessage $Status ${WM_SETFONT} $1 1
    SetCtlColors $Status ${COLOR_TEXT} ${COLOR_BACK}
  FunctionEnd

  ; Brings the bar NSIS fills over from its hidden page, as a thin line.
  Function ${UN}Worky.Bar
    ${If} ${Silent}
      Return
    ${EndIf}
    FindWindow $0 "#32770" "" $HWNDPARENT
    GetDlgItem $1 $0 1004
    ${If} $1 = 0
      Return
    ${EndIf}
    System::Call "user32::SetWindowLongW(p r1, i -16, i 0x50000001)"
    System::Call 'uxtheme::SetWindowTheme(p r1, w " ", w " ")'
    SendMessage $1 ${PBM_SETBARCOLOR} 0 ${BGR_BAR}
    SendMessage $1 ${PBM_SETBKCOLOR} 0 ${BGR_TRACK}
    System::Call "user32::SetParent(p r1, p $HWNDPARENT)"
    !insertmacro Scaled $2 70
    !insertmacro Scaled $3 172
    !insertmacro Scaled $4 160
    !insertmacro Scaled $5 3
    ; Without a theme the control gives itself a sunken edge.
    System::Call "user32::SetWindowLongW(p r1, i -20, i 0)"
    System::Call "user32::SetWindowPos(p r1, p 0, i r2, i r3, i r4, i r5, i 0x64)"
  FunctionEnd
!macroend
