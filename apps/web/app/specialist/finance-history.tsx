"use client";
import {useEffect,useRef,useState} from "react";
import type {SpecialistFinanceHistory} from "../../../../packages/contracts/src/generated/apgic-v1";
import {requireSpecialistFinanceHistory} from "../../../../packages/contracts/src/specialist-finance-history";
import {beneficiaryAmountLabel,describePayout,describeSettlement,reconciliationLabels} from "../../../../packages/contracts/src/finance-order-status";
import {formatFinanceMinor} from "../../../../packages/contracts/src/finance-money";

const pageSize=20;
const paymentLabels:Record<string,string>={NOT_STARTED:"Оплата не начата",CREATED:"Попытка создана",SENT:"Ожидает подтверждения",PENDING:"Ожидает подтверждения",AMBIGUOUS:"Требуется сверка",FAILED_TERMINAL:"Неуспешная попытка",SUCCEEDED:"Локальный статус успешный"};
const refundLabels:Record<string,string>={NOT_REQUESTED:"Нет запроса",REQUESTED:"Запрошен",SENT:"Ожидает банка",PENDING:"Ожидает банка",AMBIGUOUS:"Требуется сверка",FAILED_TERMINAL:"Неуспешный возврат",SUCCEEDED:"Локальный статус успешный"};

export function SpecialistFinanceHistoryView(){
  const [page,setPage]=useState<SpecialistFinanceHistory|null>(null);
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  const path=useRef<string[]>([""]);
  const active=useRef<AbortController|null>(null);
  const expire=useRef<ReturnType<typeof setTimeout>|null>(null);
  const clear=()=>{
    active.current?.abort();active.current=null;
    if(expire.current!==null){clearTimeout(expire.current);expire.current=null;}
    setPage(null);setBusy(false);
  };
  async function load(){
    clear();setError("");setBusy(true);
    const controller=new AbortController();active.current=controller;
    const timeout=setTimeout(()=>controller.abort(),8000);
    try{
      const cursor=path.current.at(-1)??"";
      const query=new URLSearchParams({limit:String(pageSize)});
      if(cursor)query.set("after",cursor);
      const response=await fetch("/v1/finance/specialist/orders?"+query,{credentials:"include",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});
      if(response.status===401||response.status===403)throw new Error("Сессия не подтверждена. Войдите снова.");
      if(response.status===404){path.current=[""];throw new Error("Страница больше недоступна. Обновите историю.");}
      if(!response.ok)throw new Error("Не удалось получить историю расчётов.");
      const result=requireSpecialistFinanceHistory(await response.json(),pageSize);
      if(active.current!==controller||controller.signal.aborted)return;
      setPage(result);
      expire.current=setTimeout(()=>{clear();setError("Сведения устарели. Обновите историю.");},60000);
    }catch(cause){
      if(active.current===controller)setError(controller.signal.aborted?"Сервер не ответил вовремя. Повторите проверку.":cause instanceof Error&&cause.message!=="FINANCE_HISTORY_INVALID"?cause.message:"Сервер вернул непроверенные сведения.");
    }finally{
      clearTimeout(timeout);
      if(active.current===controller){active.current=null;setBusy(false);}
    }
  }
  useEffect(()=>{
    void load();
    const visibility=()=>{
      if(document.visibilityState!=="visible"){clear();setError("");}
      else {path.current=[""];void load();}
    };
    document.addEventListener("visibilitychange",visibility);
    return ()=>{
      document.removeEventListener("visibilitychange",visibility);
      active.current?.abort();active.current=null;
      if(expire.current!==null)clearTimeout(expire.current);
    };
  // Each mount or visibility return obtains a new server read.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  },[]);
  const money=(raw:number|string,currency:string)=>formatFinanceMinor(raw,currency,"symbol");
  const time=(value:string)=>new Date(value).toLocaleString("ru-RU");
  return <section className="panel" aria-label="История расчётов по консультациям">
    <h3>История расчётов по консультациям</h3>
    <p>Платёжный провайдер принимает и распределяет деньги. Здесь отражены ваши консультационные заказы, а не внутренний кошелёк. Курсы и другие услуги в этот раздел пока не входят.</p>
    <button type="button" disabled={busy} onClick={()=>{path.current=[""];void load();}}>{busy?"Проверяем…":"Обновить историю"}</button>
    {error&&<p role="alert">{error}</p>}
    {page&&<>
      <p role="status">Сведения APGIC на {time(page.observed_at)}.</p>
      {page.items.length===0?<p>Нет консультационных заказов на этой странице.</p>:<ul className="finance-history-list">
        {page.items.map(item=>{
          const s=item.status;
          return <li key={s.order_id} className="journey-stage">
            <h4>Заказ {s.order_id}</h4>
            <dl>
              <dt>Заказ зафиксирован</dt><dd>{time(item.order_snapshot_at)}</dd>
              <dt>Стоимость</dt><dd>{money(s.total_amount_minor,s.currency)}</dd>
              <dt>Оплата</dt><dd>{item.payment_captured_at?"Подтверждена: "+time(item.payment_captured_at):paymentLabels[item.payment_state]}</dd>
              <dt>Комиссия по условиям заказа</dt><dd>{money(item.order_commission_minor,s.currency)} (не факт перечисления)</dd>
              <dt>Комиссия в сформированном расчёте</dt><dd>{s.platform_fee_minor===undefined?"Расчёт ещё не подтверждён":money(s.platform_fee_minor,s.currency)}</dd>
              <dt>{beneficiaryAmountLabel(s)}</dt><dd>{s.beneficiary_amount_minor===undefined?"Расчёт ещё не подтверждён":money(s.beneficiary_amount_minor,s.currency)}</dd>
              <dt>Возврат</dt><dd>{refundLabels[item.refund_state]}; зафиксировано в APGIC {money(item.confirmed_refund_minor,s.currency)}</dd>
              <dt>Расчёт</dt><dd>{describeSettlement(s)}</dd>
              <dt>Выплата</dt><dd>{describePayout(s)}</dd>
              <dt>Сверка</dt><dd>{reconciliationLabels[s.reconciliation_outcome]}</dd>
            </dl>
          </li>;
        })}
      </ul>}
      <nav aria-label="Страницы истории расчётов">
        <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
        <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
      </nav>
    </>}
  </section>;
}
