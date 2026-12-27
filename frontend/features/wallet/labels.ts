import {WalletService} from '@/lib/services/wallet';

export const loadWalletBiz = () => WalletService.listBizTypes().then((data) => data.biz_types);
