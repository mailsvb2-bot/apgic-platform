"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {requireAcademySellerBankHistory,type AcademySellerBankHistory} from "../../../packages/contracts/src/academy-seller-bank-history.ts";
const money=(minor:number)=>`${(minor/100).toLocaleString("ru-RU")} ₽`;
const date=(value:string)=>new Date(value).toLocaleString("ru-RU");
const pageLimit=20;
const paymentLabels:Record<string,string>={CREATED:"Заказ создан",SENT:"Ожидание ответа банка",PENDING:"Оплата в обработке",SUCCEEDED:"Завершённое состояние оплаты",FAILED_TERMINAL:"Оплата не завершена",AMBIGUOUS:"Состояние не определено"};
const refundLabels:Record<string,string>={NOT_REQUESTED:"Не запрошен",REQUESTED:"Запрошен",SENT:"Передан банку",PENDING:"В обработке",SUCCEEDED:"Терминальное состояние — требуется денежное доказательство",FAILED_TERMINAL:"Не исполнен",AMBIGUOUS:"Состояние не определено"};
export function AcademySellerBankHistoryView({onSessionLost}:{onSessionLost:()=>void}){
 const [page,setPage]=useState<AcademySellerBankHistory|null>(null),[error,setError]=useState(""),[loading,setLoading]=useState(false);
 const epoch=useRef(0),account=useRef<string|null>(null),cursor=useRef("");
 const read=useCallback(async(after:string,clear:boolean)=>{
  const current=++epoch.current;cursor.current=after;if(clear)setPage(null);setLoading(true);setError("");
  try{
   const query=new URLSearchParams({limit:String(pageLimit)});if(after)query.set("cursor",after);
   const response=await fetch(`/v1/academy/author/bank/orders?${query}`,{credentials:"same-origin",cache:"no-store",signal:AbortSignal.timeout(10000)});
   if(current!==epoch.current)return;
   if(response.status===401||response.status===403){setPage(null);account.current=null;onSessionLost();return;}
   if(!response.ok)throw new Error("История продаж курсов недоступна.");
   const result=requireAcademySellerBankHistory(await response.json(),pageLimit);if(current!==epoch.current)return;
   if(account.current&&account.current!==result.identity_id){setPage(null);account.current=null;onSessionLost();return;}
   account.current=result.identity_id;setPage(result);
  }catch(cause){if(current===epoch.current){setPage(null);setError(cause instanceof Error?cause.message:"История продаж курсов недоступна.");}}
  finally{if(current===epoch.current)setLoading(false);}
 },[onSessionLost]);
 useEffect(()=>{
  account.current=null;void read("",true);
  const focus=()=>{if(document.visibilityState==="visible")void read(cursor.current,true);else{epoch.current++;setPage(null);}};
  window.addEventListener("focus",focus);document.addEventListener("visibilitychange",focus);
  const refresh=setInterval(()=>{if(document.visibilityState==="visible")void read(cursor.current,false);},10000);
  return ()=>{epoch.current++;clearInterval(refresh);window.removeEventListener("focus",focus);document.removeEventListener("visibilitychange",focus);};
 },[read]);
 return <section className="how-section" aria-label="История банковских продаж курсов">
  <h2>История банковских продаж курсов</h2>
  <p>Показаны заказы, относящиеся к вашему действующему коммерческому владению. Условия комиссии сохранены на момент покупки; это не начисление и не выплата. Покупки из магазинов приложений учитываются в общем отчёте валовых оплат.</p>
  <button type="button" disabled={loading} onClick={()=>void read("",true)}>Обновить продажи</button>
  {error?<p role="alert">{error}</p>:!page?<p role="status">Проверяем историю на сервере…</p>:page.orders.length===0?<p>Банковских заказов курсов в вашем коммерческом владении пока нет.</p>:<div className="how-grid">{page.orders.map(row=><article key={row.order_id} className="panel" aria-label={`Заказ ${row.course_title}`}>
   <h3>{row.course_title}</h3><time dateTime={row.ordered_at}>{date(row.ordered_at)}</time>
   <p>Заказ: {money(row.amount_minor)} · {paymentLabels[row.payment_state]}</p>
   <p>Подтверждённое списание: {row.captured_minor===undefined?"нет подтверждённого доказательства":money(row.captured_minor)}</p>
   {row.captured_at&&<p>Дата списания: {date(row.captured_at)}</p>}
   <p>Условие комиссии заказа: {money(row.order_commission_minor)}.</p>
   <p>Возврат: {row.verified_refund_minor!==undefined?`подтверждено ${money(row.verified_refund_minor)}`:refundLabels[row.refund_state]}</p>
   {row.refund_confirmed_at&&<p>Дата возврата: {date(row.refund_confirmed_at)}</p>}
   {row.requires_reconciliation&&<p role="status">Требуется сверка с провайдером.</p>}
   <p>Фискальный чек: не подтверждён в APGIC. Выплата: нет подтверждённого доказательства.</p>
  </article>)}</div>}
  {page?.next_cursor&&<button type="button" disabled={loading} onClick={()=>void read(page.next_cursor!,true)}>Более ранние продажи</button>}
  {cursor.current&&<button type="button" disabled={loading} onClick={()=>void read("",true)}>Новые продажи</button>}
 </section>;
}
