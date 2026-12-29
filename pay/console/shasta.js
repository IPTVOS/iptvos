"use strict";
const el=id=>document.getElementById(id);
const link=location.hash.slice(1);
// A buyer must see the network. The same 0x address exists on several.
const live=document.documentElement.dataset.mainnet==="true";
const nets=live?{TRON:"TRON",Ethereum:"Ethereum",BSC:"BNB Smart Chain"}:
  {Shasta:"TRON · Shasta",Sepolia:"Ethereum · Sepolia","BSC Testnet":"BNB Smart Chain · Testnet"};
// Wallets and exchanges ask for the token standard. Native coins have none.
const standard={TRON:"TRC20",Ethereum:"ERC20",BSC:"BEP20"};
const marks={BTC:"₿",LTC:"Ł",ETH:"Ξ",BNB:"B",TRX:"T",USDT:"₮",USDC:"$"};
const native=["BTC","LTC","ETH","BNB","TRX"];
const slow="Transfer found. Ethereum confirms it for good in about 15 minutes. Do not send again.";
const stamp=t=>new Date(t*1000).toLocaleString();
let timer, busy=false, bill, offset, checked;
function hideAddress(){
  el("destination").hidden=true;
  el("address").textContent=el("send").textContent="";
  el("qr").removeAttribute("src");
  el("qr").hidden=el("left").hidden=true;
}
function tick(){
  if (!bill) return;
  const left=bill.Expires-Math.floor((Date.now()+offset)/1000);
  if(!el("destination").hidden && (left<=0 || Date.now()-checked>20000)){
    hideAddress();
    el("help").textContent="Wait for a fresh payment status. Do not send funds.";
  }
  el("clock").textContent=!el("destination").hidden ?
    Math.floor(left/60)+":"+String(left%60).padStart(2,"0")+" left" : "";
  el("left").hidden=el("destination").hidden || !(bill.Expires>bill.Opened);
  if(!el("left").hidden){el("left").max=bill.Expires-bill.Opened; el("left").value=left;}
}
// The colour of the state, and the next step once it is paid.
function mood(state,seen){
  el("state").className="pill "+(state==="Paid"?"paid":state==="Review"?"amber":["Expired","Monitoring"].includes(state)?"":seen||state==="Received"?"blue":"pending");
  document.body.classList.toggle("is-paid",state==="Paid");
  el("shop").className=state==="Paid"?"btn primary":"link";
}
function choose({Bill:b,Merchant,Now,Offers,Price}){
  bill=null;
  hideAddress();
  const open=b.State==="Choose";
  const text={merchant:Merchant,reference:b.Order,amount:Price,"amount-label":"Price",state:open?"Pending":"Expired",clock:"",
    expires:stamp(b.Expires),help:!open?"This payment has expired. Start again in the shop.":
      Offers?"Choose a coin on a network that your wallet supports. The address and the amount are then reserved for you.":"No coin is ready right now. Try again in a few minutes.",
    "bill-note":"Checked "+new Date().toLocaleTimeString()};
  for(const [id,value] of Object.entries(text)) el(id).textContent=value;
  el("initial").textContent=(Merchant||"")[0]||"";
  for(const id of ["received","received-label","price","price-label"]) el(id).hidden=true;
  mood(open?"Waiting":"Expired");
  el("time-label").textContent="Choose a coin by";
  const groups=new Map();
  for(const o of open&&Offers||[]){
    const button=document.createElement("button");
    const pay=o.Amount?"Pay "+o.Amount+" "+o.Asset:"Pay with "+o.Asset,net=nets[o.Network];
    const part=(tag,text,kind="")=>{const e=document.createElement(tag); e.textContent=text; e.className=kind; return e;};
    button.className="choice";
    button.setAttribute("aria-label",pay+(net?" on "+net:"")+(o.Network!=="Shasta"&&!native.includes(o.Asset)&&standard[o.Network]?" ("+standard[o.Network]+")":""));
    button.append(part("span",marks[o.Asset]||o.Asset[0],"coin "+o.Asset),part("strong",o.Asset),
      part("span",native.includes(o.Asset)?"":standard[o.Network]||"","muted"),part("span",o.Amount||"Shown next",o.Amount?"sum":"sum muted"));
    button.onclick=()=>refresh(o);
    const title=nets[o.Network]||(live?"Bitcoin and Litecoin":"Bitcoin and Litecoin · Test network");
    if(!groups.has(title)) groups.set(title,[]);
    groups.get(title).push(button);
  }
  el("choices").replaceChildren(...[...groups].map(([title,buttons])=>{
    const box=document.createElement("section"),label=document.createElement("small"),row=document.createElement("div");
    label.textContent=title;
    row.className="choice-list";
    row.append(...buttons);
    box.append(label,row);
    return box;
  }));
  el("choices").hidden=!(open&&Offers);
  el("invoice").hidden=false;
  return open;
}
function render(view){
  const {Bill:b,Current,Merchant,Now,Price,Redirect}=view;
  if(Price){
    for(const id of ["delivery","delivery-label"]) el(id).hidden=true;
    el("scope").textContent=live?"Payment page by 11Pay":"11Pay on test networks · No real money.";
    document.querySelector(".way").append(el("back"));
    el("back").hidden=!Redirect;
    if(Redirect && /^https?:/.test(Redirect)) el("shop").href=Redirect;
  }
  if(b.State==="Choose"||b.State==="Closed") return choose(view);
  el("choices").hidden=true;
  mood(b.State,b.Seen);
  for(const id of ["received","received-label"]) el(id).hidden=false;
  for(const id of ["price","price-label"]) el(id).hidden=!Price;
  el("price").textContent=Price||"";
  bill=b;
  checked=Date.now();
  offset=Now*1000-checked;
  const messages={
    Waiting:"Send the exact amount once from a separate Shasta account. Already sent? Wait for finality. Do not send again.",
    Pending:"Only send the remaining balance if your earlier transfers have all finalized.",
    Received:"Exact transfer received. Verifying payment. Do not send again.",
    Monitoring:"Payment time is over. We are checking finalized blocks. Do not send funds.",
    Review:"Contact the merchant for review. Do not send more funds.",
    Paid:live?"Payment verified. Thank you.":"Payment verified. Your test receipt is ready.",
    Expired:"This invoice has expired. Ask for a new invoice."
  };
  const coin=b.Network==="Bitcart";
  const net=nets[b.Network]&&nets[b.Network]+(b.Contract&&standard[b.Network]?" ("+standard[b.Network]+")":"");
  if(net && b.Network!=="Shasta")
    messages.Waiting="Send exactly this amount once. Already sent? Wait. Do not send again.";
  messages.Waiting+=" The full amount must arrive after all fees.";
  // A contract that pays out coins leaves no plain transfer behind.
  if(net && !b.Contract) messages.Waiting+=" Use a normal wallet. Payments from an exchange or a smart contract wallet may need a manual check.";
  if(coin){
    messages.Waiting="Send the exact amount once. The full amount must arrive after all fees. Already sent? Wait. Do not send again.";
    messages.Monitoring="Payment time is over. We are checking the network. Do not send funds.";
    messages.Received="Payment found. Waiting for network confirmations. Do not send again.";
  }
  if(b.Seen) messages.Waiting=messages.Pending=messages.Monitoring=["Sepolia","Ethereum"].includes(b.Network)?slow:"Transfer found. Waiting for the network. Do not send again.";
  const active=["Waiting","Pending","Monitoring","Received"].includes(b.State);
  const topUp=b.State==="Pending" && b.Exception==="Underpayment" && b.Due && b.Address && Current;
  const excess=b.State==="Paid" && b.Exception==="Overpayment";
  const late=b.State==="Expired" && b.Exception==="Late payment";
  if(b.Exception==="Underpayment") messages.Expired="Payment window closed. Contact the merchant about your partial payment.";
  if(late) messages.Expired="Payment arrived late. Contact the merchant. Do not send again.";
  if(excess) messages.Paid="Payment verified. Contact the merchant about the excess. No more funds are due.";
  if(b.State==="Pending" && !topUp && !b.Seen) messages.Pending="Balance unavailable. Do not send funds.";
  const states={Waiting:"Pending",Received:"Processing",Paid:live?"Paid":"Paid · Test",Review:"Needs review",Monitoring:"Expired"};
  const status=b.Seen && active ? "Confirming" : states[b.State] || b.State;
  el("total-label").hidden=el("total").hidden=!topUp;
  el("extra-label").hidden=el("extra").hidden=!excess;
  el("value").textContent=topUp?"Copy balance":"Copy amount";
  el("monitor-label").hidden=el("until").hidden=b.State!=="Monitoring" || !b.Until;
  const text={merchant:Merchant,reference:b.Order,amount:(topUp?b.Due:b.Expected)+" "+b.Asset,
    "amount-label":topUp?"Remaining balance":"Invoice total",
    total:b.Expected+" "+b.Asset,extra:excess?b.Excess+" "+b.Asset:"",
    state:status+(b.Exception?" · "+b.Exception:""),received:b.State==="Review"||late?"Under review":b.Received+" "+b.Asset,
    expires:stamp(b.Delivered || b.Expires),until:stamp(b.Until),delivery:b.Delivered?"Simulated once":"None",
    network:net?"Only send on "+net:"",
    contract:!net||b.Network==="Shasta"?(coin?(live?"Send "+b.Asset+" only":"Test "+b.Asset+" only"):b.Contract?"Shasta TRC20 · "+b.Contract:"Native TRX · Shasta"):
      b.Contract?b.Asset+" contract · "+b.Contract:"Native "+b.Asset,
    help:!Current&&active?"Scanner delayed. Do not send funds.":messages[b.State],
    "bill-note":"Checked "+new Date().toLocaleTimeString()+(active?" · Updates by itself":"")};
  for(const [id,value] of Object.entries(text)) el(id).textContent=value;
  el("initial").textContent=(Merchant||"")[0]||"";
  el("network").hidden=!net;
  hideAddress();
  if(Current && (b.State==="Waiting" || topUp) && b.Address){
    el("address").textContent=b.Address;
    el("send").textContent=text.amount;
    el("send-label").textContent=topUp?"Balance to send":"Amount to send";
    if(/^[A-Za-z0-9+/]+=*$/.test(view.QR||"")){el("qr").src="data:image/png;base64,"+view.QR; el("qr").hidden=false;}
    el("destination").hidden=false;
  }
  el("time-label").textContent=b.Delivered?"Paid at":"Payment deadline";
  el("invoice").hidden=false;
  el("print").hidden=!b.Delivered;
  tick();
  return active;
}
async function refresh(offer){
  if(busy || document.hidden) return;
  clearTimeout(timer);
  busy=true;
  el("refresh").disabled=true;
  for(const b of el("choices").querySelectorAll("button")) b.disabled=true;
  let retry=true;
  try{
    if(!/^[0-9a-f]{48}$/.test(link)){retry=false;throw Error();}
    const r=await fetch(offer?"api/test-choose":"api/test-invoice",{method:"POST",credentials:"omit",cache:"no-store",
      signal:AbortSignal.timeout(offer?12000:6500),headers:{"Content-Type":"application/json","X-11Pay":"console"},
      body:JSON.stringify(offer?{Link:link,Network:offer.Network,Asset:offer.Asset}:{Link:link})});
    if(offer && (r.status===422 || r.status===503)){
      const {error}=await r.json();
      el("bill-note").textContent=error.code==="no_receiver"?"No address is free for this coin right now. Choose another one or try again later.":error.message;
      for(const b of el("choices").querySelectorAll("button")) b.disabled=false;
      return;
    }
    if(!r.ok) throw Error();
    retry=render(await r.json());
  }catch{
    bill=null;
    hideAddress();
    // The way back to the shop stays when the invoice is not shown.
    el("refresh").before(el("back"));
    el("invoice").hidden=true;
    el("print").hidden=true;
    el("bill-note").textContent="Invoice unavailable. Check the link or retry. Do not send funds.";
  }finally{
    busy=false;
    el("refresh").disabled=false;
    if(retry)timer=setTimeout(()=>refresh(),8000);
  }
}
for(const id of ["copy","value"]) el(id).onclick=async()=>{
  tick();
  if(!bill || el("destination").hidden) return;
  try{
    await navigator.clipboard.writeText(id==="copy"?bill.Address:bill.State==="Pending"?bill.Due:bill.Expected);
    el("bill-note").textContent=id==="copy"?"Address copied":"Amount copied";
  }catch{el("bill-note").textContent="Select the text to copy it manually.";}
};
el("refresh").onclick=()=>refresh();
el("print").onclick=()=>window.print();
window.addEventListener("hashchange",()=>location.reload());
document.addEventListener("visibilitychange",()=>{hideAddress();refresh();});
setInterval(tick,1000);
refresh();
