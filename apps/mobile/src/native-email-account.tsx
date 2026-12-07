import React,{useEffect,useRef,useState} from "react";
import {Pressable,Text,TextInput,View} from "react-native";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {clearUserScopedLocalState,secureCredentialStorage} from "./secure-local-storage.ts";

type Mode="login"|"register"|"reset"|"complete";
type AccountStatus={authenticated:boolean;legacy_session:boolean;email:string;registration_available:boolean;privileged:boolean};

async function accountRequest(path:string,body?:object):Promise<Response>{
 return fetch(new URL("/v1/account/email/"+path,canonicalAPGICOrigin).toString(),{
  method:body===undefined?"GET":"POST",credentials:"include",cache:"no-store",
  headers:{Accept:"application/json","Content-Type":"application/json",Origin:canonicalAPGICOrigin},
  ...(body===undefined?{}:{body:JSON.stringify(body)}),
 });
}

export default function NativeEmailAccount({onChanged}:{onChanged:()=>void}){
 const [mode,setMode]=useState<Mode>("login");
 const [email,setEmail]=useState("");
 const [password,setPassword]=useState("");
 const [repeat,setRepeat]=useState("");
 const [code,setCode]=useState("");
 const [proof,setProof]=useState("");
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const [account,setAccount]=useState<AccountStatus|null>(null);
 const lock=useRef(false);
 useEffect(()=>{
  let active=true;
  accountRequest("status").then(async r=>{if(r.ok&&active)setAccount(await r.json() as AccountStatus)}).catch(()=>{});
  return()=>{active=false};
 },[]);
 function change(next:Mode){setMode(next);setPassword("");setRepeat("");setCode("");setNotice("");}
 async function submit(){
  if(lock.current)return;
  if(mode==="complete"&&(password.length<12||password!==repeat)){setNotice("Пароли должны совпадать, не менее 12 символов.");return;}
  const token=proof.trim().match(/^(?:https:\/\/apgic\.ru\/account#(?:register|reset)=)?([A-Za-z0-9_-]{43})$/)?.[1];
  if(mode==="complete"&&!token){setNotice("Вставьте ссылку или код из письма.");return;}
  lock.current=true;setBusy(true);setNotice("");
  try{
   const body=mode==="login"?{email,password,code}:mode==="complete"?{token,password}:{email};
   const r=await accountRequest(mode,body);
   if(!r.ok)throw new Error(r.status===429?"Слишком много попыток.":r.status===409?"Сначала сохраните доступ к текущему аккаунту.":"Не удалось выполнить запрос.");
   if(mode==="login"||mode==="complete"){
    setProof("");
    try{await clearUserScopedLocalState();await secureCredentialStorage.clear();}
    finally{onChanged();}
   }
   else{change("complete");setNotice("Скопируйте ссылку из письма в приложение. Не передавайте её другим.");}
  }catch(e){setNotice(e instanceof Error?e.message:"Не удалось выполнить запрос.");}
  finally{setPassword("");setRepeat("");setCode("");setBusy(false);lock.current=false;}
 }
 async function logout(){
  if(lock.current)return;
  lock.current=true;setBusy(true);
  try{
   const r=await accountRequest("logout",{});
   if(!r.ok)throw new Error("Сначала привяжите email или повторите попытку.");
   try{await clearUserScopedLocalState();await secureCredentialStorage.clear();}
   finally{onChanged();}
  }catch(e){setNotice(e instanceof Error?e.message:"Выход недоступен.");}
  finally{lock.current=false;setBusy(false);}
 }
 return <View accessibilityLabel="Учётная запись APGIC" style={{padding:12,gap:8,borderWidth:1,borderColor:"#9ca3af",borderRadius:8}}>
  <Text>{account?.authenticated?account.email:"Вход и регистрация"}</Text>
  {account?.legacy_session?<Text>Привяжите email, чтобы сохранить текущий аккаунт.</Text>:null}
  {account?.registration_available===false?<Text>Отправка писем временно недоступна.</Text>:null}
  {mode!=="complete"?<TextInput accessibilityLabel="Email" autoCapitalize="none" keyboardType="email-address" autoCorrect={false} value={email} onChangeText={setEmail} editable={!busy} placeholder="Email"/>:null}
  {mode==="complete"?<TextInput accessibilityLabel="Ссылка из письма" autoCapitalize="none" autoCorrect={false} value={proof} onChangeText={setProof} editable={!busy} placeholder="Ссылка или код из письма"/>:null}
  {mode==="login"||mode==="complete"?<TextInput accessibilityLabel="Пароль" secureTextEntry value={password} onChangeText={setPassword} editable={!busy} placeholder="Пароль"/>:null}
  {mode==="complete"?<TextInput accessibilityLabel="Повторите пароль" secureTextEntry value={repeat} onChangeText={setRepeat} editable={!busy} placeholder="Повторите пароль"/>:null}
  {mode==="login"?<TextInput accessibilityLabel="Код администратора" keyboardType="number-pad" maxLength={6} value={code} onChangeText={setCode} editable={!busy} placeholder="Код администратора, если назначен"/>:null}
  <Pressable accessibilityRole="button" disabled={busy||((mode==="register"||mode==="reset")&&account?.registration_available===false)} onPress={()=>void submit()}><Text>{mode==="login"?"Войти":mode==="complete"?"Подтвердить и установить пароль":"Отправить письмо"}</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("register")}><Text>Регистрация</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("login")}><Text>Вход</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("reset")}><Text>Забыли пароль?</Text></Pressable>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>change("complete")}><Text>У меня есть письмо</Text></Pressable>
  {account?.authenticated?<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void logout()}><Text>Выйти</Text></Pressable>:null}
  <Text accessibilityLiveRegion="polite">{notice}</Text>
 </View>;
}
