!macro NSIS_HOOK_POSTINSTALL
  FileOpen $0 "$INSTDIR\.synccat-installed" w
  FileWrite $0 "nsis"
  FileClose $0
!macroend

!macro NSIS_HOOK_POSTUNINSTALL
  Delete "$INSTDIR\.synccat-installed"
!macroend
