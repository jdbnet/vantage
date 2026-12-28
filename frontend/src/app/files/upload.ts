/** Files from the user's computer: reading folders out of a drop or a picker. */

export interface UploadTree {
  /** Relative folder paths, parents before their children. */
  folders: string[];
  files: { folder: string; file: File }[];
}

export function hasFiles(event: DragEvent): boolean {
  return !!event.dataTransfer?.types.includes('Files');
}

/**
 * Takes a file drag for this element. It stops there because the desktop
 * runtime refuses any file drag that reaches the document.
 */
export function acceptFiles(event: DragEvent): void {
  event.preventDefault();
  event.stopPropagation();
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
}

/** Must be called straight from the drop handler: the browser empties the drop afterwards. */
export function treeFromDrop(data: DataTransfer): Promise<UploadTree> {
  const roots: (FileSystemEntry | File)[] = [];
  for (const item of Array.from(data.items)) {
    if (item.kind !== 'file') continue;
    const root = item.webkitGetAsEntry?.() ?? item.getAsFile();
    if (root) roots.push(root);
  }
  return walk(roots);
}

async function walk(roots: (FileSystemEntry | File)[]): Promise<UploadTree> {
  const tree: UploadTree = { folders: [], files: [] };
  const visit = async (entry: FileSystemEntry, folder: string): Promise<void> => {
    if (entry.isFile) {
      const file = await new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject));
      tree.files.push({ folder, file });
      return;
    }
    const path = folder ? `${folder}/${entry.name}` : entry.name;
    tree.folders.push(path);
    const reader = (entry as FileSystemDirectoryEntry).createReader();
    // Entries arrive in batches, ending with an empty one.
    for (;;) {
      const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));
      if (!batch.length) return;
      for (const child of batch) await visit(child, path);
    }
  };
  for (const root of roots) {
    if (root instanceof File) tree.files.push({ folder: '', file: root });
    else await visit(root, '');
  }
  return tree;
}

/** For pickers. A folder picker reports each file's path, but not empty folders. */
export function treeFromFiles(files: File[]): UploadTree {
  const folders = new Set<string>();
  const out = files.map((file) => {
    const parts = (file.webkitRelativePath || file.name).split('/').slice(0, -1);
    parts.forEach((_, i) => folders.add(parts.slice(0, i + 1).join('/')));
    return { folder: parts.join('/'), file };
  });
  return { folders: [...folders], files: out };
}

/** The names a tree would add to the folder it is uploaded into. */
export function topNames(tree: UploadTree): string[] {
  return [
    ...tree.folders.filter((f) => !f.includes('/')),
    ...tree.files.filter((f) => !f.folder).map((f) => f.file.name),
  ];
}
