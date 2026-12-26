"use client";
import {useEffect,useRef,useState} from "react";
import type {FinanceCaptureReadback as CaptureReadback} from "../../../packages/contracts/src/generated/apgic-v1";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money";

const proofs: Record<string,string> = {
 SIGNED_CAPTURE_RECORDED:"Подписанное подтверждение оплаты и запись учета сохранены",
 SIGNED_RECOVERY_QUEUED:"Подписанное уведомление ожидает обработки; оплата ещё не доказана",
 REVIEW_REQUIRED:"Доказательства противоречивы или неполны; требуется проверка",
 NOT_PROVEN:"Подписанное подтверждение оплаты отсутствует",
};
const observations: Record<string,string> = {
 BANK_CONFIRMED_AT_OBSERVATION:"Банк подтвердил состояние при предыдущем опросе; это не подтверждает текущий статус оплаты",
 NOT_CHECKED:"Нет результата опроса",
 CHECKING:"Опрос ещё не завершён",
 BANK_CONFIGURATION_UNAVAILABLE:"Конфигурация банка недоступна",
 NO_CONFIRMED_READBACK:"Подтверждённое состояние не получено",
 CHECKS_EXHAUSTED:"Автоматические повторные опросы исчерпаны",
 CHECK_INTERRUPTED:"Предыдущий опрос прерван",
};
const attemptStates:Record<string,string>={CREATED:"Создана",SENT:"Отправлена",PENDING:"Ожидает подтверждения",AMBIGUOUS:"Результат неясен",SUCCEEDED:"Завершена",FAILED_TERMINAL:"Отклонена"};
const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
function isDate(v:unknown):v is string{return typeof v==="string"&&Number.isFinite(Date.parse(v));}
export function isCaptureReadback(value:unknown,id:string): value is CaptureReadback {
 if(!value||typeof value!=="object")return false;
 const r=value as Partial<CaptureReadback>;
 return r.attempt_id===id&&typeof r.order_id==="string"&&uuid.test(r.order_id)&&typeof r.attempt_state==="string"&&Object.hasOwn(attemptStates,r.attempt_state)
 &&isDate(r.observed_at)&&Number.isSafeInteger(r.amount_minor)&&Number(r.amount_minor)>0&&r.currency==="RUB"
 &&typeof r.capture_proof==="string"&&Object.hasOwn(proofs,r.capture_proof)
 &&typeof r.observation_status==="string"&&Object.hasOwn(observations,r.observation_status)
 &&Number.isInteger(r.observation_attempts)&&Number(r.observation_attempts)>=0&&Number(r.observation_attempts)<=12
 &&(r.capture_proof==="SIGNED_CAPTURE_RECORDED"?isDate(r.captured_at):r.captured_at===undefined)
 &&(r.observation_status==="BANK_CONFIRMED_AT_OBSERVATION"?isDate(r.bank_observed_confirmed_at):r.bank_observed_confirmed_at===undefined)
 &&(r.capture_proof!=="SIGNED_RECOVERY_QUEUED"||isDate(r.recovery_received_at))
 &&(r.recovery_received_at===undefined||isDate(r.recovery_received_at))&&(r.retry_after===undefined||isDate(r.retry_after));
}
export default function FinanceCaptureReadback({onStepUpRequired}:{onStepUpRequired:()=>void}){
 const [id,setId]=useState(""),[result,setResult]=useState<CaptureReadback|null>(null),[busy,setBusy]=useState(false),[message,setMessage]=useState("");
 const request=useRef<AbortController|null>(null),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 function invalidate(){request.current?.abort();request.current=null;if(expiry.current)clearTimeout(expiry.current);expiry.current=null;setResult(null);setBusy(false);}
 useEffect(()=>{
  const clear=()=>{if(document.visibilityState!=="visible"){invalidate();setMessage("Для просмотра обновите доказательства.");}};
  document.addEventListener("visibilitychange",clear);
  return()=>{document.removeEventListener("visibilitychange",clear);request.current?.abort();request.current=null;if(expiry.current)clearTimeout(expiry.current);};
 },[]);
 async function read(){
  const target=id.trim().toLowerCase();if(!uuid.test(target)||request.current)return;
  invalidate();setMessage("");setBusy(true);
  const controller=new AbortController();request.current=controller;
  try{
   const response=await fetch("/v1/finance/operations/capture-attempts/"+encodeURIComponent(target),{credentials:"include",cache:"no-store",signal:controller.signal});
   if(request.current!==controller)return;
   if(response.status===428){onStepUpRequired();setMessage("Подтвердите личность в общем блоке MFA и повторите проверку.");return;}
   if(response.status===401||response.status===403){setMessage("Доступ к доказательствам больше не подтверждён.");return;}
   if(response.status===404){setMessage("Банковская попытка с таким ID не найдена.");return;}
   if(!response.ok)throw Error();
   const payload:unknown=await response.json();if(request.current!==controller)return;
   if(document.visibilityState!=="visible"||!isCaptureReadback(payload,target))throw Error();
   setResult(payload);
   expiry.current=setTimeout(()=>{setResult(null);setMessage("Снимок устарел. Повторите проверку.");},30_000);
  }catch{if(request.current===controller)setMessage("Получить подтверждение сервера не удалось.");}
  finally{if(request.current===controller){request.current=null;setBusy(false);}}
 }
 const date=(v:string)=>new Date(v).toLocaleString("ru-RU");
 return <section aria-label="Доказательства банковской оплаты">
  <h2>Проверить попытку банковской оплаты</h2>
  <p>Введите ID попытки из очереди диагностики. Проверка читает только сохранённые доказательства и не обращается в банк, не повторяет списание и не выдаёт доступ.</p>
  <label htmlFor="finance-capture-attempt">ID попытки оплаты</label>
  <input id="finance-capture-attempt" value={id} onChange={e=>{invalidate();setMessage("");setId(e.target.value);}}/>
  <button type="button" disabled={busy||!uuid.test(id.trim())} onClick={()=>void read()}>{busy?"Проверяем…":"Проверить доказательства оплаты"}</button>
  {message&&<p role="status">{message}</p>}
  {result&&<dl>
   <dt>ID заказа</dt><dd>{result.order_id}</dd>
   <dt>Сумма попытки (не доказательство списания)</dt><dd>{formatFinanceMinor(result.amount_minor,result.currency,"symbol")}</dd>
   <dt>Состояние попытки</dt><dd>{attemptStates[result.attempt_state]}</dd>
   <dt>Подписанное подтверждение</dt><dd>{proofs[result.capture_proof]}</dd>
   {result.captured_at&&<><dt>Записанное подтверждение</dt><dd>{date(result.captured_at)}</dd></>}
   {result.recovery_received_at&&<><dt>Уведомление поступило в очередь</dt><dd>{date(result.recovery_received_at)}</dd></>}
   <dt>Диагностика банка</dt><dd>{observations[result.observation_status]}</dd>
   {result.bank_observed_confirmed_at&&<><dt>Предыдущий результат банка</dt><dd>{date(result.bank_observed_confirmed_at)}</dd></>}
   <dt>Количество опросов</dt><dd>{result.observation_attempts}</dd>
   {result.retry_after&&<><dt>Следующая возможная проверка</dt><dd>{date(result.retry_after)}</dd></>}
   <dt>Снимок сервера</dt><dd>{date(result.observed_at)}</dd>
  </dl>}
 </section>;
}
