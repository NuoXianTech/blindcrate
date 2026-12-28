import {useState} from 'react';
import {Copy, Download} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {clientConfig} from './agent-config';

export function AgentGuide({url}: {url: string}) {
  const [client, setClient] = useState('Codex');
  const example = clientConfig(client, url);
  return (
    <details className="min-w-0">
      <summary className="cursor-pointer font-medium">接入指南与配置示例</summary>
      <div className="mt-3 grid min-w-0 gap-2 text-xs leading-5">
        <Select value={client} onValueChange={setClient}>
          <SelectTrigger aria-label="客户端"><SelectValue /></SelectTrigger>
          <SelectContent>
            {['Codex', 'Claude Code', 'Cursor'].map((name) => <SelectItem key={name} value={name}>{name}</SelectItem>)}
          </SelectContent>
        </Select>
        <p>将密钥保存到客户端的环境变量 BLINDCRATE_TOKEN，重启客户端。
          {client === 'Codex' ? '在终端执行以下命令。' : `将以下配置合并到 ${client === 'Cursor' ? '~/.cursor/mcp.json' : '.mcp.json'}。`}</p>
        <pre className="whitespace-pre-wrap break-all rounded-md bg-muted p-3">{example}</pre>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" type="button" variant="outline" onClick={async () => {
            try {
              await navigator.clipboard.writeText(example);
              toast.success('已复制配置');
            } catch {
              toast.error('请手动复制配置');
            }
          }}><Copy />复制配置</Button>
          <Button size="sm" variant="outline" asChild><a href="/api/v1/agent-tokens/skill" download><Download />下载 Skill</a></Button>
        </div>
        <p className="text-muted-foreground">解压后将 blindcrate 文件夹放入客户端的技能目录。若工具缺失，请刷新 MCP 连接。</p>
      </div>
    </details>
  );
}

export function ConnectionCheck({secret}: {secret: string}) {
  const [tools, setTools] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const check = async () => {
    setBusy(true);
    setTools([]);
    try {
      const res = await fetch('/api/v1/mcp', {
        method: 'POST', credentials: 'omit', redirect: 'error', signal: AbortSignal.timeout(10000),
        headers: {
          'Authorization': `Bearer ${secret}`, 'MCP-Protocol-Version': '2025-11-25',
          'Accept': 'application/json, text/event-stream', 'Content-Type': 'application/json',
        },
        body: JSON.stringify({jsonrpc: '2.0', id: 1, method: 'tools/list', params: {}}),
      });
      if (!res.ok) throw new Error(String(res.status));
      const body = await res.json();
      const names = body.result?.tools?.map((tool: {name: string}) => tool.name);
      if (!names?.length) throw new Error();
      setTools(names);
    } catch {
      toast.error('连接失败，请检查 HTTPS、代理配置和密钥状态');
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="grid gap-2">
      <Button type="button" variant="outline" disabled={busy} onClick={check}>{busy ? '正在检查…' : '检查连接'}</Button>
      {tools.length > 0 && <p className="break-all text-xs text-muted-foreground">连接正常，服务提供 {tools.length} 个工具。实际权限以密钥为准。<br />{tools.join(' · ')}</p>}
    </div>
  );
}
