import {ResourceSelect} from '@/components/form/ResourceSelect';
import {CurrencyIcon} from '@/features/wallet';
import type {Currency} from '@/lib/services/wallet';

interface CurrencySelectProps {
  id?: string;
  currencies: Pick<Currency, 'code' | 'name' | 'is_enabled'>[];
  clearLabel?: string;
  allowDisabled?: boolean;
  value: string;
  onChange: (code: string) => void;
  disabled?: boolean;
}

export function CurrencySelect({currencies, ...props}: CurrencySelectProps) {
  return (
    <ResourceSelect {...props} placeholder={props.clearLabel ?? '选择货币'} icon={(code) => <CurrencyIcon currency={code} />}
      options={currencies.map((c) => ({value: c.code, label: c.name, hint: c.code, disabled: !c.is_enabled}))} />
  );
}
