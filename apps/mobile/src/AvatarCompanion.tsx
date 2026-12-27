import React,{useEffect,useRef,useState} from "react";
import {Linking,Pressable,ScrollView,Text,TextInput,View} from "react-native";
import {actNativePersona,listNativePersonas,openNativePersona,sendNativePersona,readNativeActivePersona,
 type PersonaCard,type PersonaMode,type PersonaSession,type PersonaStart} from "./mobile-persona-client.ts";

import type {PersonaAdmission} from "../../../packages/contracts/src/persona-package-admission.ts";
type Entry={side:"user"|"assistant";text:string};
export function AvatarCompanion({apiOrigin}:{apiOrigin:string}){
 const [catalog,setCatalog]=useState<PersonaCard[]>([]);
 const [available,setAvailable]=useState(false);
 const [admission,setAdmission]=useState<PersonaAdmission>();
 const [attempt,setAttempt]=useState<{key:string;input:PersonaStart;admission:PersonaAdmission}|null>(null);
 const starting=useRef(false), epoch=useRef(0);
 const [refresh,setRefresh]=useState(0);
 const [statusPending,setStatusPending]=useState(true);
 const [selected,setSelected]=useState("");
 const [mode,setMode]=useState<PersonaMode>("TEXT");
 const [session,setSession]=useState<PersonaSession|null>(null);
 const [launchURL,setLaunchURL]=useState("");
 const [message,setMessage]=useState("");
 const [draft,setDraft]=useState("");
 const [lines,setLines]=useState<Entry[]>([]);
 const [busy,setBusy]=useState(false);
 useEffect(()=>{
  let alive=true;setStatusPending(true);
  listNativePersonas(apiOrigin).then(async result=>{
   if(!alive)return;
   setCatalog(result.personas);setAvailable(result.available);setAdmission(result.admission);
   if(result.personas.length){const p=result.personas[0];setSelected(p.id);setMode(p.supports_text?"TEXT":p.supports_video?"VIDEO":"VOICE");}
   if(result.admission?.package_required&&!result.admission.identity_id)return null;
   return readNativeActivePersona(apiOrigin,fetch,result.admission?.identity_id);
  }).then(resumed=>{
    if(!alive||!resumed)return;
    setSession(resumed);setLaunchURL("");setLines([]);
    setSelected((resumed as PersonaSession & {persona_id?:string}).persona_id||"");
    setMessage("Сессия восстановлена без сохранения переписки на устройстве.");
  }).catch(()=>{if(alive){setAdmission(undefined);setMessage("Предыдущий разговор нельзя подтвердить. Можно обратиться к живому специалисту.");}}).finally(()=>{if(alive)setStatusPending(false)});
  return()=>{alive=false;epoch.current++;starting.current=false};
 },[apiOrigin,refresh]);
 const choose=(p:PersonaCard)=>{setSelected(p.id);setMode(p.supports_text?"TEXT":p.supports_video?"VIDEO":"VOICE")};
 async function start(){
  const p=catalog.find(x=>x.id===selected);if(!p||busy||statusPending||starting.current||!admission)return;
  if(admission.package_required&&(!admission.identity_id||(!attempt&&admission.available_units<1)))return;
  starting.current=true;const generation=epoch.current;
  setBusy(true);setMessage("");
  try{
   const input:PersonaStart={persona_id:p.id,session_purpose:"LISTEN",mode,language:p.language,style:"CALM",privacy_mode:"PRIVATE_EPHEMERAL"};
   const pending=attempt??{key:`avatar-${Date.now()}-${Math.random().toString(36).slice(2)}`,input,admission};
   if(admission.package_required)setAttempt(pending);
   const result=await openNativePersona(apiOrigin,pending.input,pending.key,fetch,pending.admission);
   if(generation!==epoch.current)return;
   setAttempt(null);
   setSession(result.session);setLaunchURL(result.transport.launch_url);setLines([]);
   setMessage(result.transport.mode===mode?"Сессия готова для разговора.":"Провайдер согласовал другой режим разговора.");
  }catch(e){if(generation===epoch.current){if(e instanceof Error&&(e.message==="PERSONA_START_CLOSED"||e.message==="PERSONA_PACKAGE_CONTEXT_CHANGED"||e.message==="PERSONA_OTHER_START_PENDING")){setAttempt(null);setAdmission(undefined);setRefresh(x=>x+1);}setMessage(e instanceof Error?e.message:"ИИ-персонаж недоступен")}}
  finally{if(generation===epoch.current){starting.current=false;setBusy(false)}}
 }
 async function send(){
  if(!session||session.state!=="ACTIVE"||busy||!draft.trim())return;
  const input=draft.trim();setDraft("");setLines(prev=>[...prev,{side:"user",text:input}]);setBusy(true);setMessage("");
  try{
   const answer=await sendNativePersona(apiOrigin,session.session_id,input);
   setLines(prev=>[...prev,{side:"assistant",text:answer}]);
  }catch(e){setMessage(e instanceof Error?e.message:"Провайдер не ответил. Поддельный ответ не показан.")}
  finally{setBusy(false)}
 }
 async function action(kind:"END"|"HUMAN_HANDOFF"|"SAFETY_ESCALATE"){
  if(!session||busy)return;
  setBusy(true);
  try{
   const updated=await actNativePersona(apiOrigin,session.session_id,kind);
   setSession(kind==="END"&&updated.provider_close==="CONFIRMED"?null:updated.session);setLaunchURL("");setLines([]);setDraft("");
   if(kind==="END"&&updated.provider_close==="CONFIRMED"&&admission?.package_required){setAdmission(undefined);setRefresh(x=>x+1);}
   if(updated.provider_close==="DELIVERY_UNCERTAIN")setMessage("Доступ закрыт, но удаление у внешнего провайдера пока не подтверждено.");
   else if(kind==="HUMAN_HANDOFF")setMessage("Аватар остановлен. Сформулируйте отдельный запрос живому специалисту; история не передаётся.");
   else if(kind==="SAFETY_ESCALATE")setMessage("При непосредственной опасности обратитесь в местную экстренную службу или к человеку рядом.");
   else setMessage("Разговор завершён. Временные сообщения удалены.");
  }catch(e){setMessage(e instanceof Error?e.message:"Невозможно подтвердить завершение")}
  finally{setBusy(false)}
 }
 const button=(label:string,onPress:()=>void,disabled=false)=><Pressable accessibilityRole="button" accessibilityLabel={label}
  style={{borderWidth:1,borderRadius:8,padding:12,minHeight:48,opacity:disabled?0.6:1}} disabled={busy||disabled} onPress={onPress}><Text>{label}</Text></Pressable>;
 const item=catalog.find(x=>x.id===selected);
 // Keep HelpIntent and the production client journey unobstructed when the
 // external model or reviewed catalog has not been provisioned.
 if(!available && !session) return null;
 return <View style={{gap:10,padding:12,borderWidth:1,borderRadius:12}}>
  <Text accessibilityRole="header" style={{fontSize:22,fontWeight:"700"}}>Поговорить с ИИ-персонажем</Text>
  <Text>ИИ — не человек и не специалист. Не диагностирует, не лечит, не заменяет экстренную помощь.</Text>
  <Text>Сообщения хранятся временно в памяти приложения и в памяти провайдера, но не сохраняются в APGIC.</Text>
  {message?<Text accessibilityRole="alert">{message}</Text>:null}
  {!session&&available?<>
   {catalog.map(p=><React.Fragment key={p.id}>{button((p.id===selected?"✓ ":"")+p.label,()=>choose(p),Boolean(attempt))}</React.Fragment>)}
   {item?.supports_text?button((mode==="TEXT"?"✓ ":"")+"Текстовый разговор",()=>setMode("TEXT"),Boolean(attempt)):null}
   {item?.supports_video?button((mode==="VIDEO"?"✓ ":"")+"Видео через внешний транспорт",()=>setMode("VIDEO"),Boolean(attempt)):null}
   {item?.supports_voice?button((mode==="VOICE"?"✓ ":"")+"Голос через внешний транспорт",()=>setMode("VOICE"),Boolean(attempt)):null}
   {admission?.package_required?<Text>Доступно подтверждённых ИИ-сессий: {admission.available_units}. Новый разговор использует одну сессию; повторное подтверждение не расходует ещё одну.</Text>:null}
   {button(attempt?"Проверить начатую сессию":admission?.package_required?"Начать и использовать 1 ИИ-сессию":"Начать приватный разговор",()=>void start(),statusPending||!admission||(admission.package_required&&(!admission.identity_id||(!attempt&&admission.available_units<1))))}
  </>:!session?<Text>Нет подключённого проверенного ИИ-провайдера. Живой специалист доступен независимо от ИИ.</Text>:<>
   <Text>Состояние: {session.state}. Режим: {session.mode}</Text>
   {session.state==="ACTIVE"&&launchURL?button("Открыть внешний разговор",()=>{void Linking.openURL(launchURL)}):null}
   {session.state==="ACTIVE"&&!launchURL&&session.mode==="VOICE"?<Text>На мобильном устройстве голосовой ввод без внешнего транспорта пока не поддерживается; доступен текстовый ввод.</Text>:null}
   {session.state==="ACTIVE"&&!launchURL?<View style={{gap:8}}>
    <ScrollView style={{maxHeight:260}} accessibilityLabel="Временные сообщения">
     {lines.map((x,i)=><Text key={i} style={{padding:6}}><Text style={{fontWeight:"bold"}}>{x.side==="user"?"Вы: ":"ИИ: "}</Text>{x.text}</Text>)}
    </ScrollView>
    <TextInput accessibilityLabel="Сообщение ИИ-персонажу" multiline maxLength={2000} value={draft} onChangeText={setDraft}
     editable={!busy} placeholder="Введите сообщение" style={{borderWidth:1,borderRadius:8,padding:10,minHeight:58}}/>
    {button("Отправить ИИ",()=>void send(),!draft.trim())}
   </View>:null}
   {button("Перейти к человеку — отключить ИИ",()=>void action("HUMAN_HANDOFF"))}
   {button("Нужна срочная помощь — отключить ИИ",()=>void action("SAFETY_ESCALATE"))}
   {button("Завершить и очистить разговор",()=>void action("END"))}
  </>}
  <Text>Переход к специалисту требует нового запроса, без передачи приватного разговора.</Text>
 </View>;
}
