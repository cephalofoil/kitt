// What the Claude Code mod keeps as state. `sync-core.ts` puts this under the shared types to make
// `claude/types/index.d.ts`: Claude Code wants that file to stand alone, with no import in it.

declare module 'claude-code' {
  interface PluginState {
    'pr-watch': {
      snapshot: PrWatchSnapshot | null
      git: PrWatchGit | null
      hiddenPr: string | null
      hiddenRebase: string | null
      isLoaded: boolean
      /** What a key is doing right now, as the band shows it; null when none is. */
      doing: string | null
      /** The key whose steps failed, why, and the few words Claude is sent when the person has it resolved. */
      halted: { key: string; why: string; text: string } | null
    }
  }
}
