import pkg from '@/package.json';
import {AdminGuard} from '@/components/common/auth';
import {AdminNav, AdminVersion} from '@/components/common/layout';

const FRONTEND_VERSION = {
  version: (process.env.NEXT_PUBLIC_APP_VERSION || pkg.version).replace(/^v/, ''),
  commit: process.env.NEXT_PUBLIC_APP_COMMIT || '',
  build_time: process.env.NEXT_PUBLIC_APP_BUILD_TIME || '',
};

/** 管理页面布局, 仅管理员可见; 后端接口同样会校验管理员; 页面入口见 lib/nav.ts */
export default function AdminLayout({children}: LayoutProps<'/admin'>) {
  return (
    <AdminGuard>
      <AdminNav />
      {children}
      <AdminVersion frontend={FRONTEND_VERSION} />
    </AdminGuard>
  );
}
