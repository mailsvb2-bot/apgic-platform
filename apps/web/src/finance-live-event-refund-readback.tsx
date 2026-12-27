"use client";
import {useEffect,useRef,useState} from "react";
import type {FinanceLiveEventRefundReadback as Readback} from "../../../packages/contracts/src/generated/apgic-v1";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money";
import {loadClientPersonal} from "./client-personal-api";
import {isID,states,proofs,observations,isLiveEventRefundReadback} from "../../../packages/contracts/src/live-event-refund-readback";
export default function FinanceLiveEventRefundReadback({onStepUpRequired}:{onStepUpRequired:()=>void}){
 const [id,setId]=useState(""),[result,setResult]=useState<Readback|null>(null),[busy,setBusy]=useState(false),[message,setMessage]=useState("");
 const active=useRef<AbortController|null>(null),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 function invalidate(){active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);expiry.current=null;setResult(null);setBusy(false);}
 useEffect(()=>{
  const hash=()=>{invalidate();setMessage("");const value=window.location.hash.slice(1);const target=value.startsWith("live-refund=")?value.slice(12):"";if(isID(target))setId(target);};
  const reset=()=>{invalidate();setMessage("Для просмотра повторите проверку.");};
  hash();window.addEventListener("hashchange",hash);window.addEventListener("apgic:client-session-established",reset);window.addEventListener("focus",reset);window.addEventListener("pagehide",reset);
  document.addEventListener("visibilitychange",reset);
  return()=>{window.removeEventListener("hashchange",hash);window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("focus",reset);window.removeEventListener("pagehide",reset);document.removeEventListener("visibilitychange",reset);active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[]);
 async function read(){
  const target=id.trim().toLowerCase();if(!isID(target)||active.current)return;
  invalidate();setBusy(true);setMessage("");
  const c=new AbortController();active.current=c;const current=()=>active.current===c&&!c.signal.aborted;
  const timer=setTimeout(()=>{if(current()){invalidate();setMessage("Проверка не завершилась вовремя.");}},8000);
  try{
   const before=await loadClientPersonal("",c.signal);if(!current())return;
   const response=await fetch("/v1/finance/operations/live-event-refunds/"+target,{credentials:"include",cache:"no-store",headers:{"X-Finance-Identity":before.identity_id},signal:c.signal});if(!current())return;
   if(response.status===428){onStepUpRequired();setMessage("Подтвердите личность в общем блоке MFA и повторите проверку.");return;}
   if(response.status===401||response.status===403){setMessage("Доступ к доказательствам больше не подтверждён.");return;}
   if(response.status===404){setMessage("Возврат мероприятия не найден.");return;}
   if(!response.ok)throw Error();
   const value:unknown=await response.json();if(!current())return;
   const after=await loadClientPersonal("",c.signal);if(!current())return;
   if(document.visibilityState!=="visible"||after.identity_id!==before.identity_id||!isLiveEventRefundReadback(value,target,before.identity_id))throw Error();
   setResult(value);expiry.current=setTimeout(()=>{setResult(null);setMessage("Снимок устарел. Повторите проверку.");},30_000);
  }catch{if(current())setMessage("Получить подтверждение сервера не удалось.");}
  finally{clearTimeout(timer);if(current()){active.current=null;setBusy(false);}}
 }
 const stamp=(v:string)=>new Date(v).toLocaleString("ru-RU");
 return <section aria-label="Доказательства возврата мероприятия">
 <h2>Проверить возврат мероприятия</h2><p>Введите ID возврата. Даже после исчезновения из очереди исходный резерв и доказательства доступны по этому ID. Проверка не обращается в банк, не отправляет Cancel и не разрешает выплату.</p>
 <label htmlFor="finance-live-refund">ID возврата мероприятия</label><input id="finance-live-refund" value={id} onChange={e=>{invalidate();setMessage("");setId(e.target.value);}} autoComplete="off"/>
 <button type="button" disabled={busy||!isID(id.trim())} onClick={()=>void read()}>{busy?"Проверяем…":"Проверить доказательства возврата"}</button>
 {message&&<p role="status">{message}</p>}
 {result&&<dl>
 <dt>Возврат</dt><dd>{result.refund_id}</dd><dt>Исходный заказ</dt><dd>{result.order_id}</dd><dt>Попытка оплаты</dt><dd>{result.attempt_id}</dd><dt>Мероприятие</dt><dd>{result.event_id}</dd><dt>Исходный резерв</dt><dd>{result.hold_id}</dd>
 <dt>Основание</dt><dd>{result.policy==="live-event-late-capture-v1"?"Оплата после закрытия резерва":"Организатор отменил мероприятие до допуска"}</dd>
 <dt>Запрошенная сумма</dt><dd>{formatFinanceMinor(result.amount_minor,result.currency)}</dd>
 <dt>Подтверждённое исходное списание</dt><dd>{result.captured_minor===undefined?"Не доказано":formatFinanceMinor(result.captured_minor,result.currency)}</dd>
 <dt>Состояние</dt><dd>{states[result.refund_state]}</dd><dt>Доказательство возврата</dt><dd>{proofs[result.refund_proof]}</dd>
 {result.verified_refund_minor!==undefined&&<><dt>Подтверждённый возврат</dt><dd>{formatFinanceMinor(result.verified_refund_minor,result.currency)}</dd><dt>Записанное подтверждение</dt><dd>{stamp(result.verified_refund_at!)}</dd></>}
 {result.recovery_received_at&&<><dt>Уведомление поступило в очередь</dt><dd>{stamp(result.recovery_received_at)}</dd></>}
 <dt>Диагностика банка</dt><dd>{observations[result.observation_status]}</dd>{result.bank_observed_refunded_at&&<><dt>Предыдущий опрос</dt><dd>{stamp(result.bank_observed_refunded_at)}</dd></>}
 {result.retry_after&&<><dt>Следующая возможная проверка</dt><dd>{stamp(result.retry_after)}</dd></>}
 <dt>Снимок APGIC</dt><dd>{stamp(result.observed_at)}</dd>
 </dl>}</section>;
}
