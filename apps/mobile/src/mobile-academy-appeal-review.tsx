import React,{useCallback,useEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,TextInput,View} from "react-native";
import {academyAppealDecision,academyAppealDefinitiveRejection,watchAcademyAppealQueue,type AcademyAppealDecision,type AcademyAppealReviewWork} from "../../../packages/contracts/src/academy-access.ts";
import {readConfirmedAcademyAppealQueue,submitConfirmedAcademyAppeal,readConfirmedAcademyAppealReceipt,type ConfirmedAppealCommand,type ConfirmedAppealRequest} from "../../../packages/contracts/src/academy-appeal-confirmed.ts";
import {academyReadWithDeadline} from "./mobile-academy-session.ts";

type Request=<T>(path:string,method:"GET"|"POST",body:unknown,signal:AbortSignal,owner?:string)=>Promise<T>;
export default function NativeAcademyAppealReview({request}:{request:Request}){
 const [open,setOpen]=useState(false),[items,setItems]=useState<AcademyAppealReviewWork[]>([]);
 const [cursor,setCursor]=useState<string|undefined>(undefined),[nextCursor,setNextCursor]=useState<string|undefined>(undefined);
 const [draft,setDraft]=useState<string|null>(null),[evidence,setEvidence]=useState("");
 const [pending,setPending]=useState<ConfirmedAppealCommand|null>(null),[busy,setBusy]=useState(false),[notice,setNotice]=useState("");
 const generation=useRef(0),running=useRef(false),owner=useRef<string|undefined>(undefined);
 const close=useCallback(()=>{
  generation.current++;running.current=false;owner.current=undefined;setCursor(undefined);setNextCursor(undefined);setOpen(false);setItems([]);setDraft(null);setEvidence("");setPending(null);setBusy(false);
 },[]);
 useEffect(()=>{
  const subscription=AppState.addEventListener("change",state=>{if(state!=="active"){close();setNotice("");}});
  return ()=>{subscription.remove();generation.current++;};
 },[close]);
 useEffect(()=>{
  if(!open||busy||pending)return;
  const epoch=generation.current;
  return watchAcademyAppealQueue(async signal=>{
   const value=await readConfirmedAcademyAppealQueue((path,body,expected)=>request(path,"GET",body,signal,expected),owner.current,cursor);
   if(epoch!==generation.current||signal.aborted)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
   owner.current=value.identity;setNextCursor(value.nextCursor);return {appeals:value.appeals};
  },
   ()=>epoch===generation.current&&AppState.currentState==="active",
   list=>{setItems(list);if(draft&&!list.some(item=>item.id===draft&&item.state==="UNDER_REVIEW")){setDraft(null);setEvidence("");}},
   (error)=>{close();setNotice((error as {status?:number})?.status===409?"Очередь изменилась. Откройте её заново с первой страницы.":"Очередь апелляций не подтверждена. Нужны действующие полномочия независимого проверяющего.");});
 },[open,busy,pending,draft,cursor,close,request]);
 const navigate=(after?:string)=>{
  if(busy||pending||running.current||!owner.current||after===cursor)return;
  generation.current++;setItems([]);setNextCursor(undefined);setDraft(null);setEvidence("");setCursor(after);
 };
 const submit=async(work?:AcademyAppealReviewWork,decision?:AcademyAppealDecision["input"]["decision"])=>{
  if(running.current||!open||AppState.currentState!=="active")return;
  let exact:ConfirmedAppealCommand;
  const recovery=pending!==null;
  try {
   if(!owner.current)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
   exact=pending??{owner:owner.current,decision:academyAppealDecision(work!,decision!,decision==="UNDER_REVIEW"?"":evidence)};
   if(exact.owner!==owner.current)throw Error("ACADEMY_APPEAL_SESSION_CHANGED");
  }catch{setNotice("Проверьте полномочия, решение и основание.");return;}
  running.current=true;const epoch=++generation.current;
  setPending(exact);setBusy(true);setCursor(undefined);setNextCursor(undefined);setItems([]);setDraft(null);setEvidence("");
  try{
   const send:ConfirmedAppealRequest=(path,body,expected)=>academyReadWithDeadline(signal=>request(path,body===undefined?"GET":"POST",body,signal,expected),15000);
   if(recovery)await readConfirmedAcademyAppealReceipt(send,exact);
   else await submitConfirmedAcademyAppeal(send,exact);
   if(epoch!==generation.current)return;
   setPending(null);setNotice(exact.decision.input.decision==="UNDER_REVIEW"?"Апелляция принята на независимый пересмотр.":"Решение по апелляции подтверждено. Исходная оценка сохранена.");
  }catch(error){
   if(epoch!==generation.current)return;
   if(academyAppealDefinitiveRejection(error)){close();setNotice("Решение отклонено сервером. Откройте очередь заново.");}
   else setNotice("Ответ не подтверждён. Проверьте сохранённое решение без повторной отправки.");
  }finally{if(epoch===generation.current){running.current=false;setBusy(false);}}
 };
 return <View accessibilityLabel="Независимый пересмотр" style={{gap:8}}>
  <Text style={{fontWeight:"700"}}>Апелляции на оценку</Text>
  <Text>Независимый пересмотр не меняет первоначальную оценку.</Text>
  {!open?<Pressable accessibilityRole="button" onPress={()=>{generation.current++;setNotice("");setOpen(true);}}><Text>Открыть независимый пересмотр</Text></Pressable>:
   <Pressable accessibilityRole="button" onPress={()=>{close();setNotice("");}}><Text>Закрыть пересмотр</Text></Pressable>}
  {notice?<Text accessibilityRole="alert">{notice}</Text>:null}
  {open&&pending?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void submit()}><Text>Проверить то же решение по апелляции</Text></Pressable>:open&&items.map(item=><View key={item.id} style={{gap:6}}>
   <Text>{item.course_title} — {item.lesson_title}</Text>
   <Text>Исходная оценка: {item.original_score}/100 · {item.original_result} · {item.rubric_version}</Text>
   {item.state==="SUBMITTED"?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void submit(item,"UNDER_REVIEW")}><Text>Принять апелляцию</Text></Pressable>:<>
    <Text>Причина: {item.reason}</Text><Text>{item.response_text}</Text><Text>Основание первоначальной оценки: {item.original_evidence_ref||"не указано"}</Text>
    {draft!==item.id?<Pressable accessibilityRole="button" onPress={()=>{setDraft(item.id);setEvidence("");}}><Text>Рассмотреть эту апелляцию</Text></Pressable>:<>
     <TextInput accessibilityLabel="Основание независимого решения" value={evidence} maxLength={2000} onChangeText={setEvidence}/>
     <Pressable accessibilityRole="button" disabled={busy||!evidence.trim()} onPress={()=>void submit(item,"UPHELD")}><Text>Удовлетворить апелляцию</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={busy||!evidence.trim()} onPress={()=>void submit(item,"REJECTED")}><Text>Отклонить апелляцию</Text></Pressable>
    </>}
   </>}
  </View>)}
  {open&&!pending&&!busy&&cursor&&<Pressable accessibilityRole="button" onPress={()=>navigate()}><Text>К началу очереди</Text></Pressable>}
  {open&&!pending&&!busy&&nextCursor&&<Pressable accessibilityRole="button" onPress={()=>navigate(nextCursor)}><Text>Следующая страница апелляций</Text></Pressable>}
  {open&&!pending&&!items.length&&<Text>Ожидание подтверждённой очереди или нет доступных апелляций.</Text>}
 </View>;
}
