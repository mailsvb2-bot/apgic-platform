import React,{useCallback,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {readBookingReportJourney,availableReportKinds,reportKindLabel,reportReceiptLabel,type BookingServiceReportView,type ReportKind,type ReportRole} from "../../../packages/contracts/src/booking-service-report.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
export default function NativeBookingServiceReport({baseURL,sessionCookie,bookingID,role="CLIENT"}:{baseURL:string;sessionCookie?:string;bookingID:string;role?:ReportRole}){
 const [view,setView]=useState<BookingServiceReportView|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const identity=useRef<string|undefined>(undefined),active=useRef(0),open=useRef(false),timer=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{active.current++;if(timer.current!==null){clearTimeout(timer.current);timer.current=null}setView(null);setBusy(false)},[]);
 const load=useCallback(async(kind?:ReportKind)=>{
  if(AppState.currentState!=="active")return;
  const expected=identity.current;if(kind&&!expected)return;clear();setError("");setBusy(true);open.current=true;
  const epoch=active.current,current=()=>epoch===active.current&&AppState.currentState==="active";
  const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),8000);
  try{
   const result=await readBookingReportJourney(bookingID,kind,(path,init)=>readPersonalSessionJSON({baseURL,sessionCookie},path,{...init,signal:controller.signal},()=>current()&&!controller.signal.aborted),expected,role);
   if(!current())return;identity.current=result.identity_id;setView(result);
   timer.current=setTimeout(()=>{clear();if(open.current)void load()},5000);
  }catch{if(current())setError("Не удалось подтвердить обращение. Сначала проверьте статус обращения.")}
  finally{clearTimeout(timeout);if(current())setBusy(false)}
 },[baseURL,sessionCookie,bookingID,clear,role]);
 useLayoutEffect(()=>{open.current=false;identity.current=undefined;clear();setError("");const sub=AppState.addEventListener("change",state=>{clear();if(state==="active"&&open.current)void load()});return()=>{sub.remove();active.current++;if(timer.current!==null)clearTimeout(timer.current)}},[load,clear]);
 return <View style={{gap:8}} accessibilityLabel="Обращение по записи">
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load()}><Text>Проверить обращения</Text></Pressable>
  {busy&&<Text accessibilityRole="summary">Проверяем…</Text>}
  {error&&<Text accessibilityRole="alert">{error}</Text>}
  {view&&<><Text>{role==="SPECIALIST"?"Ваш собственный запрос разбора технического сбоя. Он не оформляет перенос или возврат и не открывает обращения клиента.":"Обращение не является автоматически подтверждённым нарушением. Разбор технического сбоя не оформляет перенос или возврат. При непосредственной угрозе обращайтесь в местные экстренные службы."}</Text>
   {view.reports.length===0&&<Text>Обращений пока нет.</Text>}
   {view.reports.map(r=><View key={r.id}><Text>{reportKindLabel[r.kind]}</Text><Text>{reportReceiptLabel(r)}</Text><Text>Номер обращения: {r.id}</Text></View>)}
   {availableReportKinds(view).filter(k=>!view.reports.some(r=>r.kind===k)).map(k=><Pressable key={k} accessibilityRole="button" disabled={busy} onPress={()=>void load(k)} style={{minHeight:48,padding:12,borderWidth:1,borderRadius:8}}><Text>Зарегистрировать: {reportKindLabel[k]}</Text></Pressable>)}
  </>}
 </View>
}
