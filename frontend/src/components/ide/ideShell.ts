import type { InjectionKey, Ref } from 'vue'

// Asks the user before an action throws away unsaved editor changes. It
// resolves true when there are none, or when the user agrees to lose them
// and the IDE still shows the workspace it asked about.
export const confirmDiscardKey: InjectionKey<(message: string) => Promise<boolean>> = Symbol('confirmDiscard')

// What the project shell offers the panels and modals inside it.
export interface IdeShell {
  // Opens a workspace file in the editor, closing a merge request in front
  // of it first.
  openFile(path: string): void
  // The project workspace, while it is running.
  liveWorkspaceId: Readonly<Ref<number | null>>
  // Whether open files have unsaved changes.
  unsavedFiles: Readonly<Ref<boolean>>
  // Saves every open file, resolving true once none is left unsaved.
  saveAllFiles(): Promise<boolean>
}

export const ideShellKey: InjectionKey<IdeShell> = Symbol('ideShell')
