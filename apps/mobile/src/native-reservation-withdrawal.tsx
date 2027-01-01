import React,{useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {readReservations,readReservationPage,beginReservationWithdrawal,confirmReservationWithdrawal,withdrawalDefinitivelyRejected,reservationLine,type ReservationWithdrawal,type ReservationWithdrawalAttempt,type ReservationRequest} from "../../../packages/contracts/src/reservation-withdrawal.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
export default function NativeReservationWithdrawal({baseURL,sessionCookie,holdID,expectedIdentity,onChanged,onResume,disabled=false}:{baseURL:string;sessionCookie?:string;holdID?:string;expectedIdentity?:string;onChanged?:(item:ReservationWithdrawal)=>void;onResume?:(item:ReservationWithdrawal)=>void;disabled?:boolean}){
 const [rows,setRows]=useState<ReservationWithdrawal[]|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(""),[next,setNext]=useState(""),[incomplete,setIncomplete]=useState(false);
 const generation=useRef(0),lock=useRef(false),pending=useRef<ReservationWithdrawalAttempt|null>(null);
 const [awaiting,setAwaiting]=useState(false);
 const setAttempt=(value:ReservationWithdrawalAttempt|null)=>{pending.current=value;setAwaiting(!!value)};
 useLayoutEffect(()=>{const clear=(scopeChanged=false)=>{generation.current++;lock.current=false;if(scopeChanged)setAttempt(null);setRows(null);setNext("");setIncomplete(false);setBusy(false);setError(pending.current?"Снятие резерва не подтверждено. Проверьте то же действие без повторной отправки.":"")};clear(true);const sub=AppState.addEventListener("change",state=>{if(state!=="active")clear()});return()=>{generation.current++;sub.remove()}},[baseURL,sessionCookie,holdID,expectedIdentity]);
 const run=async(item?:ReservationWithdrawal,after?:string,recover=false,abandon=false)=>{
  if(disabled||lock.current||AppState.currentState!=="active")return;
  const previous=pending.current;
  if((recover||abandon)?!previous:!!previous)return;
  if(abandon)setAttempt(null);
  if(item)setAttempt({known:item});
  lock.current=true;setBusy(true);setError("");setRows(null);setNext("");setIncomplete(false);const epoch=generation.current,current=()=>epoch===generation.current&&AppState.currentState==="active";
  const request:ReservationRequest=async(path,init)=>{
   if(!current())throw Error("RESERVATION_CONTEXT_CHANGED");const controller=new AbortController();let timeout:ReturnType<typeof setTimeout>|undefined;
   const headers=new Headers(init?.headers);if(expectedIdentity)headers.set("X-Reservation-Identity",expectedIdentity);
   try{return await Promise.race([readPersonalSessionJSON({baseURL,sessionCookie},path,{...init,headers,redirect:"error",signal:controller.signal},()=>current()&&!controller.signal.aborted),new Promise<never>((_,reject)=>{timeout=setTimeout(()=>{controller.abort();reject(Error("RESERVATION_TIMEOUT"));},8000);})]);}finally{if(timeout!==undefined)clearTimeout(timeout);}
  };
  try{
   if(item||recover){
    const attempt=item?await beginReservationWithdrawal(request,item,current):previous!;
    if(!current())return;setAttempt(attempt);
    const result=await confirmReservationWithdrawal(request,attempt,current);
    if(!current())return;setAttempt(null);setRows([result]);onChanged?.(result);
   }
   else if(holdID){const fresh=await readReservations(request,holdID,expectedIdentity);if(current())setRows(fresh)}
   else{const page=await readReservationPage(request,expectedIdentity,after);if(current()){setRows(page.items);setNext(page.nextCursor);setIncomplete(!page.complete&&!page.nextCursor)}}
  }catch(cause){if(current()){
   if(item&&withdrawalDefinitivelyRejected(cause))setAttempt(null);
   setError(pending.current?"Снятие резерва не подтверждено. Проверьте то же действие без повторной отправки.":"Не удалось подтвердить состояние. Проверьте резерв заново.");
  }}
  finally{if(current()){lock.current=false;setBusy(false)}}
 };
 return <View style={{gap:8}} accessibilityLabel="Управление резервом консультации">
  <Text accessibilityRole="header">{holdID?"Управление резервом":"Мои резервы консультаций"}</Text>
  {!awaiting?<Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>void run()}><Text>{busy?"Проверяем…":"Проверить резервы"}</Text></Pressable>:<>
   <Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>void run(undefined,undefined,true)}><Text>Проверить то же снятие резерва</Text></Pressable>
   <Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>void run(undefined,undefined,false,true)}><Text>Вернуться к текущим резервам без повтора</Text></Pressable>
  </>}
  {rows?.length===0&&<Text>Нет доступных резервов.</Text>}
  {rows?.map(r=><View key={r.hold_id}><Text>{new Date(r.starts_at).toLocaleString("ru-RU")}</Text><Text accessibilityRole="summary">{reservationLine(r)}</Text>
   {!holdID&&onResume&&(r.can_withdraw||r.state==="PENDING_PAYMENT"&&Date.parse(r.expires_at)>Date.now())?<Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>onResume(r)}><Text>Проверить и продолжить оформление</Text></Pressable>:null}
   {r.can_withdraw&&<Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>void run(r)} style={{minHeight:48,padding:12,borderWidth:1,borderRadius:8}}><Text>Снять неоплаченный резерв</Text></Pressable>}
  </View>)}
  {next?<Pressable accessibilityRole="button" disabled={disabled||busy} onPress={()=>void run(undefined,next)}><Text>Следующие резервы</Text></Pressable>:null}
  {incomplete&&<Text accessibilityRole="summary">Показана только первая часть резервов. Обновите приложение после обновления сервера.</Text>}
  {error&&<Text accessibilityRole="alert">{error}</Text>}
 </View>
}
