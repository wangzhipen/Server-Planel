// A data URL back into a File, for pictures the client read from disk.
export function fileFromDataURL(dataUrl: string, name: string, type: string): File | null {
  const match = /^data:([^;,]+);base64,(.*)$/s.exec(dataUrl);
  if (!match) return null;
  try {
    const text = atob(match[2]);
    const bytes = new Uint8Array(text.length);
    for (let index = 0; index < text.length; index++) bytes[index] = text.charCodeAt(index);
    return new File([bytes], name, { type: type || match[1] });
  } catch {
    return null;
  }
}
