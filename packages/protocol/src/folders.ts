// Finding folders on the daemon's machine. See ../README.md for the meaning of
// each message. The Go side is daemon/internal/protocol/folder.go. Change both
// together.

type Empty = Record<string, never>;

export interface Folder {
  path: string;
  repo: boolean;
  /** "" when none is checked out, or when it is not known. */
  branch: string;
  /** About when something last happened in it. Only `folder.recent` has it. */
  at?: string;
}

export interface FolderList {
  folders: Folder[];
  /** Whether the search ended before it had looked everywhere. */
  truncated: boolean;
}

export interface FolderMethods {
  "folder.recent": { params: { also?: string[] }; result: FolderList };
  "folder.find": { params: { find: number; query: string }; result: FolderList };
  "folder.scan": { params: { path: string }; result: FolderList };
  "folder.stop": { params: Empty; result: Empty };
}

export interface FolderEvents {
  /** The best of what a search has found so far, in place of what was sent before. */
  "folder.found": { find: number; folders: Folder[] };
}
