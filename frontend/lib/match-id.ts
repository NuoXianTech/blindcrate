/** 只接受 UUIDv4 的规范 Base64URL 编码, 与后端 match.PublicID 一致。 */
export function isMatchId(id: string) {
  // 16 字节编码后的最后一位只含两个有效比特, 其余四位必须为零。
  if (!/^[A-Za-z0-9_-]{21}[AQgw]$/.test(id)) return false;
  const bytes = atob(id.replace(/-/g, '+').replace(/_/g, '/'));
  return (bytes.charCodeAt(6) >> 4) === 4 && (bytes.charCodeAt(8) >> 6) === 2;
}
