; NSIS compiles this file. UpdateInstaller embeds the same file and reads this
; define, so the two sides cannot drift. 0 is a finished install. 2 is a
; failed install, and an automatic update rolls that result back. This code
; means the new files are already published and only registration did not
; finish; the updater keeps those files.
!define CAGE_EXIT_REGISTRATION_INCOMPLETE 3
