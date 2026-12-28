import {InventoryService} from '@/lib/services/inventory';

export const loadInventoryBiz = () => InventoryService.listBizTypes().then((data) => data.biz_types);
