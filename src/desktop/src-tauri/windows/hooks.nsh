Var SyncCatCopyPaths
Var SyncCatRetainedPaths
Var SyncCatActualUpdateMode

!macro NSIS_HOOK_POSTINSTALL
  FileOpen $0 "$INSTDIR\.synccat-installed" w
  FileWrite $0 "nsis-manual-cleanup-v1"
  FileClose $0
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  StrCpy $SyncCatActualUpdateMode $UpdateMode
  StrCpy $SyncCatCopyPaths $DeleteAppDataCheckboxState
  ; The checkbox now copies paths. Even /DELETEAPPDATA must never enable
  ; the stock recursive removal of the data directories.
  StrCpy $DeleteAppDataCheckboxState 0

  ${If} $UpdateMode <> 1
    !insertmacro CheckIfAppIsRunning "$INSTDIR\${MAINBINARYNAME}.exe" "${PRODUCTNAME}"
    nsExec::Exec '"$INSTDIR\synccat-updater.exe" uninstall "${BUNDLEID}"'
    Pop $0
    ${If} $0 != "0"
      ${IfNot} ${Silent}
        MessageBox MB_OK|MB_ICONSTOP "Unable to verify that the installation is outside sync folders. Uninstall stopped."
      ${EndIf}
      SetErrorLevel 1
      Abort
    ${EndIf}

    ${IfNot} ${Silent}
    ${AndIf} $PassiveMode <> 1
      SetShellVarContext current
      StrCpy $SyncCatRetainedPaths "$APPDATA\${BUNDLEID}$\r$\n$LOCALAPPDATA\${BUNDLEID}"
      ${If} $SyncCatCopyPaths = 1
        Call un.SyncCatCopyRetainedPaths
      ${EndIf}
      MessageBox MB_OK|MB_ICONINFORMATION "Sync folders and application data are kept.$\r$\n$\r$\nApplication data and cache:$\r$\n$SyncCatRetainedPaths$\r$\n$\r$\nReview their contents before cleaning them up manually."
    ${EndIf}
  ${EndIf}
  ; Skip the stock deletions in Desktop and Start Menu as well. Their directories
  ; can be part of a sync space. Restore the real mode before the finish page.
  StrCpy $UpdateMode 1
!macroend

!macro NSIS_HOOK_POSTUNINSTALL
  StrCpy $UpdateMode $SyncCatActualUpdateMode
  ${If} $UpdateMode <> 1
    !insertmacro DeleteAppUserModelId
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "${PRODUCTNAME}"
  ${EndIf}
  Delete "$INSTDIR\.synccat-installed"
  RMDir "$INSTDIR"
!macroend

Function un.SyncCatCopyRetainedPaths
  StrLen $1 $SyncCatRetainedPaths
  IntOp $1 $1 + 1
  IntOp $1 $1 * 2
  System::Call 'kernel32::GlobalAlloc(i 0x42, p r1) p .r2'
  ${If} $2 = 0
    Goto copy_failed
  ${EndIf}
  System::Call 'kernel32::GlobalLock(p r2) p .r3'
  ${If} $3 = 0
    Goto free_buffer
  ${EndIf}
  StrCpy $4 $SyncCatRetainedPaths
  System::Call 'kernel32::lstrcpyW(p r3, w r4) p'
  System::Call 'kernel32::GlobalUnlock(p r2) i'
  System::Call 'user32::OpenClipboard(p $HWNDPARENT) i .r0'
  ${If} $0 = 0
    Goto free_buffer
  ${EndIf}
  System::Call 'user32::EmptyClipboard() i .r0'
  ${If} $0 <> 0
    System::Call 'user32::SetClipboardData(i 13, p r2) p .r0'
  ${EndIf}
  System::Call 'user32::CloseClipboard()'
  ${If} $0 <> 0
    Return
  ${EndIf}
free_buffer:
  System::Call 'kernel32::GlobalFree(p r2) p'
copy_failed:
  MessageBox MB_OK|MB_ICONEXCLAMATION "Could not copy the data folder paths. They will be shown on the next screen."
FunctionEnd
