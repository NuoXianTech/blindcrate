import {useState} from 'react';
import {Copy, Download} from 'lucide-react';
import {toast} from 'sonner';
import {Button} from '@/components/ui/button';
import {Select, SelectContent, SelectItem, SelectTrigger, SelectValue} from '@/components/ui/select';
import {capabilitySummary, clientConfig} from './agent-config';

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
  const [grants, setGrants] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const check = async () => {
    setBusy(true);
    setTools([]);
    setGrants(null);
    try {
      const signal = AbortSignal.timeout(10000);
      const request = async (id: number, method: string, params: object) => {
        const res = await fetch('/api/v1/mcp', {
          method: 'POST', credentials: 'omit', redirect: 'error', signal,
          headers: {
            'Authorization': `Bearer ${secret}`, 'MCP-Protocol-Version': '2025-11-25',
            'Accept': 'application/json, text/event-stream', 'Content-Type': 'application/json',
          },
          body: JSON.stringify({jsonrpc: '2.0', id, method, params}),
        });
        if (!res.ok) throw new Error(String(res.status));
        return (await res.json()).result;
      };
      const [catalog, capabilities] = await Promise.all([
        request(1, 'tools/list', {}),
        request(2, 'tools/call', {name: 'get_capabilities', arguments: {}}),
      ]);
      const names = catalog?.tools?.map((tool: {name: string}) => tool.name);
      if (!names?.length) throw new Error();
      setGrants(capabilitySummary(capabilities));
      setTools(names);
    } catch {
      toast.error('连接失败，请检查 HTTPS、代理配置和密钥状态');
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="grid gap-2">
      <Button type="button" variant="outline" disabled={busy} onClick={check}>{busy ? '正在检查…' : '检查连接与权限'}</Button>
      {tools.length > 0 && (
        <details className="text-xs text-muted-foreground">
          <summary className="cursor-pointer">服务提供的全部工具（{tools.length}）</summary>
          <p className="mt-1 break-all leading-5">{tools.join(' · ')}</p>
        </details>
      )}
      {grants && (
        <p role="status" className="text-xs leading-5 text-muted-foreground">
          连接正常。{grants.length ? `当前有效权限为${grants.join('、')}。` : '当前没有生效的对局、任务或交易权限。'}
        </p>
      )}
    </div>
  );
}
