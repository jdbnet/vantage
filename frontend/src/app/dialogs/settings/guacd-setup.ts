const IMAGE = 'guacamole/guacd:1.6.0';

/**
 * A guacd that matches this node: the same user, so both can read the RDP
 * drive, and the shared folder mounted where Vantage will tell guacd to look.
 */
export function guacdSetup(node: {
  desktop: boolean;
  runAs: string;
  sharedDir: string;
  drivePath: string;
}): { intro: string; code: string } {
  const dir = node.sharedDir || '/data/shared';
  const drive = node.drivePath.trim() || dir;
  const user = node.runAs;
  // /data is where the vantaged image keeps its files, so that is Compose.
  if (!node.desktop && dir.startsWith('/data/')) {
    const lines = user ? [`    user: "${user}"`, '    environment:', '      - HOME=/tmp'] : [];
    return {
      intro: `Add this service beside vantaged, then use guacd:4822 as the address. The volume's left side is the folder on the Docker host that vantaged has as ${dir}.`,
      code: [
        '  guacd:',
        `    image: ${IMAGE}`,
        ...lines,
        '    volumes:',
        `      - ./data/shared:${drive}`,
      ].join('\n'),
    };
  }
  const lines = [
    'docker run -d --name guacd --restart unless-stopped',
    '-p 127.0.0.1:4822:4822',
    ...(user ? [`--user ${user} -e HOME=/tmp`] : []),
    `-v "${dir}:${drive}"`,
    IMAGE,
  ];
  return {
    intro: `Run this on the machine ${node.desktop ? 'Vantage' : 'vantaged'} is on.`,
    code: lines.join(' \\\n  '),
  };
}
