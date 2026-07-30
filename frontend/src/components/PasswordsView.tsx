import { useState, useEffect, useRef } from 'react';
import { GetPasswords, AddPassword, DeletePassword, UpdatePassword, ClearClipboard, SelectAndReadImage, GeneratePasskey, TriggerManualSync } from '../../wailsjs/go/main/App';
import { LogInfo, LogError } from '../../wailsjs/runtime/runtime';
import { core } from '../../wailsjs/go/models';
import TOTPDisplay from './TOTPDisplay';
import { BrowserQRCodeReader } from '@zxing/browser';
import jsQR from 'jsqr';

export default function PasswordsView() {
  const [passwords, setPasswords] = useState<core.PasswordItem[]>([]);
  const [searchQuery, setSearchQuery] = useState('');
  
  // State: 'list', 'add', 'edit'
  const [viewState, setViewState] = useState<'list' | 'add' | 'edit'>('list');
  const [editingId, setEditingId] = useState<string | null>(null);
  
  // Form State
  const [title, setTitle] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [url, setUrl] = useState('');
  const [isFavorite, setIsFavorite] = useState(false);
  const [totpSecret, setTotpSecret] = useState('');
  const [showTotpSecret, setShowTotpSecret] = useState(false);
  const [passkeyData, setPasskeyData] = useState<core.PasskeyData | null>(null);
  const [tagsInput, setTagsInput] = useState('');
  const [notes, setNotes] = useState('');
  const [itemType, setItemType] = useState('password'); // 'password', 'secure_note', 'credit_card'
  const [historyRecords, setHistoryRecords] = useState<core.PasswordHistory[]>([]);
  
  // Copy feedback state
  const [copiedId, setCopiedId] = useState<{ id: string, type: 'username' | 'password' } | null>(null);
  
  // Custom Toast/Alert state
  const [toastMsg, setToastMsg] = useState<{ text: string, type: 'info' | 'error' | 'success' } | null>(null);
  const showToast = (text: string, type: 'info' | 'error' | 'success' = 'info') => {
    setToastMsg({ text, type });
    if (type === 'info') LogInfo("TOAST: " + text);
    if (type === 'error') LogError("TOAST ERROR: " + text);
    if (type === 'success') LogInfo("TOAST SUCCESS: " + text);
    setTimeout(() => setToastMsg(null), 5000);
  };

  // Reveal state
  const [revealedId, setRevealedId] = useState<string | null>(null);

  // Custom Delete Confirm state
  const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null);

  const getPasswordStrength = (pass: string) => {
    if (!pass) return { score: 0, text: '无', color: 'transparent', width: '0%' };
    let score = 0;
    if (pass.length >= 8) score += 1;
    if (pass.length >= 12) score += 1;
    if (/[A-Z]/.test(pass)) score += 1;
    if (/[0-9]/.test(pass)) score += 1;
    if (/[^A-Za-z0-9]/.test(pass)) score += 1;
    
    if (score < 2) return { score, text: '弱', color: '#ef4444', width: '25%' };
    if (score < 4) return { score, text: '中等', color: '#f59e0b', width: '50%' };
    if (score < 5) return { score, text: '安全', color: '#10b981', width: '75%' };
    return { score, text: '极强', color: '#10b981', width: '100%' };
  };
  const strength = getPasswordStrength(password);

  const [syncing, setSyncing] = useState(false);

  useEffect(() => {
    loadPasswords();
  }, []);

  const loadPasswords = async () => {
    try {
      const p = await GetPasswords();
      setPasswords(p || []);
    } catch (err) {
      console.error("Failed to load passwords:", err);
    }
  };

  const handleManualSync = async () => {
    setSyncing(true);
    showToast("正在拉取云端数据并合并...", "info");
    try {
      await TriggerManualSync();
      showToast("云端同步完成！", "success");
      await loadPasswords();
    } catch (err) {
      showToast("同步失败: " + String(err), "error");
    } finally {
      setSyncing(false);
    }
  };

  const clipboardTimerRef = useRef<number | null>(null);

  const handleCopy = async (id: string, text: string, type: 'username' | 'password') => {
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      setCopiedId({ id, type });
      setTimeout(() => setCopiedId(null), 2000);
      
      if (clipboardTimerRef.current) {
        clearTimeout(clipboardTimerRef.current);
      }
      clipboardTimerRef.current = window.setTimeout(() => {
        ClearClipboard();
        clipboardTimerRef.current = null;
      }, 60000);
    } catch (err) {
      console.error("Copy failed:", err);
    }
  };

  const handleReveal = (id: string) => {
    setRevealedId(id);
    setTimeout(() => {
      setRevealedId(null);
    }, 3000);
  };

  const resetForm = () => {
    setTitle('');
    setUsername('');
    setPassword('');
    setUrl('');
    setIsFavorite(false);
    setTotpSecret('');
    setPasskeyData(null);
    setTagsInput('');
    setNotes('');
    setItemType('password');
    setHistoryRecords([]);
    setEditingId(null);
  };

  const generatePassword = () => {
    const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&*()_+";
    const array = new Uint32Array(16);
    crypto.getRandomValues(array);
    let pass = "";
    for (let i = 0; i < 16; i++) {
      pass += chars[array[i] % chars.length];
    }
    setPassword(pass);
  };

  const toggleFavorite = async (item: core.PasswordItem) => {
    try {
      const updatedItem = new core.PasswordItem({
        ...item,
        isFavorite: !item.isFavorite
      });
      await UpdatePassword(updatedItem);
      loadPasswords();
    } catch (err) {
      console.error("Failed to toggle favorite:", err);
    }
  };

  const handleAddClick = () => {
    resetForm();
    setViewState(viewState === 'add' ? 'list' : 'add');
  };

  const handleEditClick = (item: core.PasswordItem) => {
    setTitle(item.title);
    setUsername(item.username);
    setPassword(item.password);
    setUrl(item.url || '');
    setIsFavorite(item.isFavorite || false);
    setTotpSecret(item.totpSecret || '');
    setShowTotpSecret(false);
    setPasskeyData(item.passkey || null);
    setTagsInput((item.tags || []).join(', '));
    setNotes(item.notes || '');
    setItemType(item.type || 'password');
    setHistoryRecords(item.history || []);
    setEditingId(item.id);
    setViewState('edit');
  };

  // Core QR decoding logic taking a dataURL
  const decodeQRFromDataURL = (dataUrl: string) => {
    LogInfo("LOG: 成功获取图片数据，准备加载 Image，长度: " + dataUrl.length);
    const img = new Image();
    img.onload = async () => {
      LogInfo("LOG: Image onload 触发，图片尺寸: " + img.width + "x" + img.height);
      let decodedText = "";
      
      // 1. 尝试使用操作系统原生的 BarcodeDetector (极速且极强)
      if ('BarcodeDetector' in window) {
        try {
          LogInfo("LOG: 尝试使用原生 BarcodeDetector 解析...");
          // @ts-ignore
          const detector = new BarcodeDetector({ formats: ['qr_code'] });
          const barcodes = await detector.detect(img);
          if (barcodes.length > 0) {
            decodedText = barcodes[0].rawValue;
            LogInfo("LOG: 原生 BarcodeDetector 解析成功！");
          }
        } catch (err) {
          LogInfo("LOG: 原生 BarcodeDetector 解析失败或不支持: " + String(err));
        }
      }
      
      // 2. 如果原生引擎失败，启用工业级 ZXing 引擎
      if (!decodedText) {
        LogInfo("LOG: 启用工业级备用引擎 ZXing...");
        try {
          const codeReader = new BrowserQRCodeReader();
          const result = await codeReader.decodeFromImageElement(img);
          if (result && result.getText()) {
            LogInfo("LOG: ZXing 解析成功，得到文本内容");
            decodedText = result.getText();
          }
        } catch (err) {
          LogInfo("LOG: ZXing 执行完毕，未能解析出结果或发生异常: " + String(err));
        }
      }

      // 3. 如果 ZXing 也失败，启用最强容错的纯 JS 引擎 jsQR
      if (!decodedText) {
        LogInfo("LOG: 启用终极备用引擎 jsQR...");
        try {
          const canvas = document.createElement("canvas");
          canvas.width = img.width;
          canvas.height = img.height;
          const ctx = canvas.getContext("2d");
          if (ctx) {
            ctx.drawImage(img, 0, 0);
            const imageData = ctx.getImageData(0, 0, canvas.width, canvas.height);
            const code = jsQR(imageData.data, imageData.width, imageData.height, {
              inversionAttempts: "attemptBoth"
            });
            if (code && code.data) {
              LogInfo("LOG: jsQR 解析成功，得到文本内容");
              decodedText = code.data;
            } else {
              LogInfo("LOG: jsQR 未能检测到二维码");
            }
          }
        } catch (err) {
          LogInfo("LOG: jsQR 发生异常: " + String(err));
        }
      }
      
      if (decodedText) {
        LogInfo("LOG: 解码出的原始文本为: " + decodedText);
        let extractedSecret = "";
        
        try {
          const parsedUrl = new URL(decodedText);
          if (parsedUrl.protocol === 'otpauth:') {
            extractedSecret = parsedUrl.searchParams.get('secret') || "";
          }
        } catch (err) {
          LogInfo("LOG: URL 解析报错: " + String(err));
        }

        // 终极正则提取兜底 (应对协议头缺失或畸形的 URL)
        if (!extractedSecret) {
          LogInfo("LOG: 标准解析失败，启动暴力正则提取...");
          const match = decodedText.match(/[?&]secret=([A-Z2-7]+)/i);
          if (match && match[1]) {
            extractedSecret = match[1];
          } else {
             // 判断是否为纯 Base32 密钥
            const cleanText = decodedText.replace(/\\s/g, '').toUpperCase();
            if (/^[A-Z2-7]+=*$/.test(cleanText) && cleanText.length >= 16) {
               extractedSecret = cleanText;
            }
          }
        }

        if (extractedSecret) {
           setTotpSecret(extractedSecret.toUpperCase());
           showToast("扫码成功！已为您强制提取并填入 TOTP 密钥。", "success");
        } else {
           showToast("解析失败：该二维码不是有效的 TOTP 凭证。", "error");
           LogInfo("ERROR: 无法从中提取 secret，原始文本: " + decodedText);
        }
      } else {
        showToast("未能在图片中检测到二维码。建议：请尽量只截取二维码的中心区域，避免背景干扰！", "error");
      }
    };
    img.onerror = () => {
      showToast("图片解码失败，无法识别该格式！", "error");
    };
    img.src = dataUrl;
  };

  const handleNativeScanQR = async () => {
    LogInfo("LOG: 触发点击扫码，准备调用后端 SelectAndReadImage");
    try {
      const dataUrl = await SelectAndReadImage();
      LogInfo("LOG: 后端接口返回, dataUrl 是否为空: " + (!dataUrl));
      if (!dataUrl) {
         LogInfo("LOG: 用户取消了文件选择或后端返回空");
         return; // cancelled
      }
      decodeQRFromDataURL(dataUrl);
    } catch (err) {
      showToast("读取图片失败 (后端抛出异常): " + String(err), "error");
    }
  };

  const handlePaste = (e: React.ClipboardEvent) => {
    if (viewState === 'list') return;
    
    const items = e.clipboardData?.items;
    if (!items) return;
    for (let i = 0; i < items.length; i++) {
      if (items[i].type.indexOf('image') !== -1) {
        const blob = items[i].getAsFile();
        if (blob) {
           const reader = new FileReader();
           reader.onload = (event) => {
             if (event.target?.result) {
               decodeQRFromDataURL(event.target.result as string);
             }
           };
           reader.onerror = () => alert("❌ 剪贴板图片读取失败！");
           reader.readAsDataURL(blob);
           
           e.preventDefault();
           return;
        }
      }
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title) return;
    if (itemType === 'password' && !password) return;
    
    const parsedTags = tagsInput.split(',').map(t => t.trim()).filter(t => t);
    
    if (viewState === 'add') {
      const newItem = new core.PasswordItem({
        id: crypto.randomUUID(),
        type: itemType,
        title,
        username,
        password,
        url,
        notes,
        isFavorite,
        totpSecret,
        tags: parsedTags,
        passkey: passkeyData || undefined
      });
      await AddPassword(newItem);
    } else if (viewState === 'edit' && editingId) {
      const updatedItem = new core.PasswordItem({
        id: editingId,
        type: itemType,
        title,
        username,
        password,
        url,
        notes,
        isFavorite,
        totpSecret,
        tags: parsedTags,
        passkey: passkeyData || undefined
      });
      await UpdatePassword(updatedItem);
    }

    setViewState('list');
    resetForm();
    loadPasswords();
  };

  const handleDelete = async (id: string) => {
    setDeleteConfirmId(id);
  };

  const confirmDelete = async () => {
    if (deleteConfirmId) {
      try {
        await DeletePassword(deleteConfirmId);
        showToast("已删除", "success");
        loadPasswords();
      } catch (err) {
        showToast("Failed to delete password: " + String(err), "error");
        console.error("Failed to delete password:", err);
      }
    }
    setDeleteConfirmId(null);
  };

  const cancelDelete = () => {
    setDeleteConfirmId(null);
  };

  const filteredPasswords = passwords.filter(p => 
    p.title.toLowerCase().includes(searchQuery.toLowerCase()) || 
    p.username.toLowerCase().includes(searchQuery.toLowerCase()) ||
    (p.url && p.url.toLowerCase().includes(searchQuery.toLowerCase())) ||
    (p.tags && p.tags.some(tag => tag.toLowerCase().includes(searchQuery.toLowerCase())))
  );

  return (
    <div className="view-container">
      <div className="view-header">
        <h2 style={{ fontSize: '1.5rem', fontWeight: 600 }}>全部密码</h2>
        
        <div className="header-actions">
          <div className="search-box">
            <span className="search-icon">🔍</span>
            <input 
              type="text" 
              placeholder="搜索密码..." 
              value={searchQuery}
              onChange={e => setSearchQuery(e.target.value)}
              className="search-input"
            />
          </div>
          
          <button 
            className="secondary-btn" 
            onClick={handleManualSync} 
            disabled={syncing}
            style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '8px', color: 'white', cursor: syncing ? 'wait' : 'pointer' }}
          >
            {syncing ? '⏳ 同步中' : '🔄 手动同步'}
          </button>

          <button className="primary-btn" onClick={handleAddClick} style={{ padding: '0.5rem 1rem' }}>
            {viewState === 'add' ? '取消新建' : '+ 新建密码'}
          </button>
        </div>
      </div>
      
      {/* 全局 Toast 通知栏 */}
      {toastMsg && (
        <div style={{ position: 'fixed', top: '20px', left: '50%', transform: 'translateX(-50%)', zIndex: 9999, background: toastMsg.type === 'error' ? 'rgba(220, 38, 38, 0.95)' : toastMsg.type === 'success' ? 'rgba(16, 185, 129, 0.95)' : 'rgba(59, 130, 246, 0.95)', color: '#fff', padding: '12px 24px', borderRadius: '8px', boxShadow: '0 4px 12px rgba(0,0,0,0.3)', backdropFilter: 'blur(8px)', display: 'flex', alignItems: 'center', gap: '8px', fontWeight: 500 }}>
          {toastMsg.type === 'error' ? '❌' : toastMsg.type === 'success' ? '✅' : 'ℹ️'} {toastMsg.text}
        </div>
      )}

      {(viewState === 'add' || viewState === 'edit') && (
        <form className="glass-panel add-form" onSubmit={handleSubmit} onPaste={handlePaste}>
          <div className="form-header">
            <h3>{viewState === 'add' ? '新建记录' : '编辑记录'}</h3>
            {viewState === 'edit' && (
              <button type="button" className="text-btn" onClick={() => setViewState('list')}>取消</button>
            )}
          </div>
          <div style={{ display: 'flex', gap: '0.4rem', marginBottom: '1.5rem', background: 'rgba(0,0,0,0.2)', padding: '0.3rem', borderRadius: '8px' }}>
            <button 
              type="button"
              onClick={() => setItemType('password')}
              disabled={viewState === 'edit'}
              style={{ flex: 1, padding: '0.6rem', borderRadius: '6px', border: 'none', background: itemType === 'password' ? 'rgba(255,255,255,0.1)' : 'transparent', color: itemType === 'password' ? '#fff' : 'rgba(255,255,255,0.5)', cursor: viewState === 'edit' ? 'not-allowed' : 'pointer', transition: 'all 0.2s', fontWeight: itemType === 'password' ? 600 : 400, boxShadow: itemType === 'password' ? '0 2px 8px rgba(0,0,0,0.2)' : 'none', opacity: viewState === 'edit' && itemType !== 'password' ? 0.3 : 1 }}
            >
              🔑 网页密码
            </button>
            <button 
              type="button"
              onClick={() => setItemType('secure_note')}
              disabled={viewState === 'edit'}
              style={{ flex: 1, padding: '0.6rem', borderRadius: '6px', border: 'none', background: itemType === 'secure_note' ? 'rgba(255,255,255,0.1)' : 'transparent', color: itemType === 'secure_note' ? '#fff' : 'rgba(255,255,255,0.5)', cursor: viewState === 'edit' ? 'not-allowed' : 'pointer', transition: 'all 0.2s', fontWeight: itemType === 'secure_note' ? 600 : 400, boxShadow: itemType === 'secure_note' ? '0 2px 8px rgba(0,0,0,0.2)' : 'none', opacity: viewState === 'edit' && itemType !== 'secure_note' ? 0.3 : 1 }}
            >
              📝 安全笔记
            </button>
            <button 
              type="button"
              onClick={() => setItemType('credit_card')}
              disabled={viewState === 'edit'}
              style={{ flex: 1, padding: '0.6rem', borderRadius: '6px', border: 'none', background: itemType === 'credit_card' ? 'rgba(255,255,255,0.1)' : 'transparent', color: itemType === 'credit_card' ? '#fff' : 'rgba(255,255,255,0.5)', cursor: viewState === 'edit' ? 'not-allowed' : 'pointer', transition: 'all 0.2s', fontWeight: itemType === 'credit_card' ? 600 : 400, boxShadow: itemType === 'credit_card' ? '0 2px 8px rgba(0,0,0,0.2)' : 'none', opacity: viewState === 'edit' && itemType !== 'credit_card' ? 0.3 : 1 }}
            >
              💳 银行卡
            </button>
            <button 
              type="button"
              onClick={() => setItemType('passkey')}
              disabled={viewState === 'edit'}
              style={{ flex: 1, padding: '0.6rem', borderRadius: '6px', border: 'none', background: itemType === 'passkey' ? 'rgba(255,255,255,0.1)' : 'transparent', color: itemType === 'passkey' ? '#fff' : 'rgba(255,255,255,0.5)', cursor: viewState === 'edit' ? 'not-allowed' : 'pointer', transition: 'all 0.2s', fontWeight: itemType === 'passkey' ? 600 : 400, boxShadow: itemType === 'passkey' ? '0 2px 8px rgba(0,0,0,0.2)' : 'none', opacity: viewState === 'edit' && itemType !== 'passkey' ? 0.3 : 1 }}
            >
              🛡️ 通行密钥
            </button>
          </div>
          
          <div style={{ display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
            <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>标题 (Title)</label>
            <input className="form-input" placeholder="例如: Github" value={title} onChange={e => setTitle(e.target.value)} required />
          </div>
          
          {itemType !== 'secure_note' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
              <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>
                {itemType === 'credit_card' ? "持卡人 (Cardholder Name)" : "用户名/邮箱 (Username)"}
              </label>
              <input className="form-input" placeholder={itemType === 'credit_card' ? "例如: 张三" : "例如: admin@example.com"} value={username} onChange={e => setUsername(e.target.value)} />
            </div>
          )}
          
          {itemType !== 'secure_note' && itemType !== 'passkey' && (
            <>
              <div style={{ display: 'flex', gap: '0.5rem', alignItems: 'flex-start' }}>
                <div style={{ flex: 1, position: 'relative', display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
                  <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>
                    {itemType === 'credit_card' ? "卡号 (Card Number)" : "密码 (Password)"}
                  </label>
                  <input 
                    className="form-input" 
                    type="password" 
                    placeholder="请输入密码..." 
                    value={password} 
                    onChange={e => setPassword(e.target.value)} 
                    required={itemType === 'password'} 
                    style={{ width: '100%', boxSizing: 'border-box' }} 
                  />
                  {password && itemType === 'password' && (
                    <div style={{ position: 'absolute', bottom: '1px', left: '1px', right: '1px', height: '3px', background: 'rgba(0,0,0,0.2)', borderRadius: '0 0 3px 3px', overflow: 'hidden' }}>
                      <div style={{ height: '100%', width: strength.width, background: strength.color, transition: 'width 0.3s ease, background-color 0.3s ease' }} />
                    </div>
                  )}
                </div>
                {itemType === 'password' && (
                  <button type="button" className="action-icon-btn" title="生成强密码" onClick={generatePassword} style={{ width: '42px', height: '42px', flexShrink: 0, marginTop: '20px' }}>🎲</button>
                )}
              </div>
              {password && itemType === 'password' && <div style={{ fontSize: '0.75rem', color: strength.color, marginTop: '-0.25rem', paddingLeft: '0.25rem' }}>密码强度: {strength.text}</div>}
            </>
          )}

          {itemType === 'credit_card' && (
            <div style={{ display: 'flex', gap: '0.5rem' }}>
              <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
                <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>到期日 (MM/YY)</label>
                <input className="form-input" placeholder="例如: 12/26" value={url} onChange={e => setUrl(e.target.value)} />
              </div>
              <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
                <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>CVV</label>
                <input className="form-input" placeholder="例如: 123" value={totpSecret} onChange={e => setTotpSecret(e.target.value)} />
              </div>
            </div>
          )}

          {(itemType === 'password' || itemType === 'passkey') && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
              <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>网址 (URL)</label>
              <input className="form-input" placeholder="例如: https://github.com" value={url} onChange={e => setUrl(e.target.value)} />
            </div>
          )}

          {itemType === 'password' && (
            <>
              <div style={{ display: 'flex', gap: '0.5rem' }}>
                <div style={{ flex: 1, position: 'relative', display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
                  <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>TOTP / 2FA 密钥</label>
                  <input 
                    className="form-input" 
                    type={showTotpSecret ? "text" : "password"}
                    placeholder="也可直接粘贴二维码图片" 
                    value={totpSecret} 
                    onChange={e => setTotpSecret(e.target.value)} 
                    style={{ width: '100%', paddingRight: '2rem', boxSizing: 'border-box' }} 
                  />
                  {totpSecret && (
                    <button 
                      type="button"
                      onClick={() => setShowTotpSecret(!showTotpSecret)}
                      style={{ position: 'absolute', right: '10px', bottom: '10px', background: 'none', border: 'none', color: 'rgba(255,255,255,0.5)', cursor: 'pointer', padding: 0 }}
                    >
                      {showTotpSecret ? '🙈' : '👁️'}
                    </button>
                  )}
                </div>
                <button type="button" className="action-icon-btn" title="扫码 / 上传二维码" onClick={handleNativeScanQR} style={{ width: '42px', height: '42px', flexShrink: 0, marginTop: '20px' }}>📷</button>
              </div>
              {totpSecret && (
                <div style={{ marginTop: '0.5rem' }}>
                  <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>实时动态码预览:</span>
                  <TOTPDisplay secret={totpSecret} itemId="preview" />
                </div>
              )}
            </>
          )}
          
          <div style={{ display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
            <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>安全备注 (Secure Notes)</label>
            <textarea className="form-input" placeholder="请填写备注..." value={notes} onChange={e => setNotes(e.target.value)} style={{ minHeight: '80px', resize: 'vertical' }} />
          </div>
          <div style={{ display: 'flex', flexDirection: 'column', gap: '0.2rem' }}>
            <label style={{ fontSize: '0.75rem', color: 'var(--text-secondary)' }}>标签 (Tags)</label>
            <input className="form-input" placeholder="用逗号分隔，如: work, email" value={tagsInput} onChange={e => setTagsInput(e.target.value)} />
          </div>
          
          {historyRecords.length > 0 && (
            <div style={{ marginTop: '1rem', fontSize: '0.85rem', color: 'var(--text-secondary)' }}>
              <h4 style={{ marginBottom: '0.5rem', borderBottom: '1px solid rgba(255,255,255,0.1)', paddingBottom: '0.2rem' }}>历史密码记录 ({historyRecords.length})</h4>
              <ul style={{ listStyle: 'none', padding: 0, margin: 0, maxHeight: '100px', overflowY: 'auto' }}>
                {[...historyRecords].reverse().map((h, idx) => (
                  <li key={idx} style={{ display: 'flex', justifyContent: 'space-between', padding: '0.2rem 0' }}>
                    <code style={{ fontFamily: 'monospace', color: '#10b981', background: 'rgba(0,0,0,0.3)', padding: '0.1rem 0.3rem', borderRadius: '3px' }}>{h.password}</code>
                    <span style={{ fontSize: '0.75rem', opacity: 0.6 }}>{new Date(h.timestamp * 1000).toLocaleString()}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}
          
          <button type="submit" className="primary-btn" style={{ marginTop: '0.5rem' }}>保存</button>
        </form>
      )}

      {viewState === 'list' && (
        <div className="password-list">
          {passwords.length === 0 ? (
            <div className="empty-state">还没有保存任何密码。</div>
          ) : filteredPasswords.length === 0 ? (
            <div className="empty-state">没有找到匹配的结果。</div>
          ) : (
            filteredPasswords.map((item) => (
              <div key={item.id} className="password-card glass-panel">
                <div className="card-info">
                  <h3 style={{ display: 'flex', alignItems: 'center', gap: '0.5rem', marginBottom: '0.5rem' }}>
                    <span style={{ fontSize: '1.2rem' }}>
                      {(!item.type || item.type === 'password') && '🔑'}
                      {item.type === 'secure_note' && '📝'}
                      {item.type === 'credit_card' && '💳'}
                      {item.type === 'passkey' && '🛡️'}
                    </span>
                    {item.title}
                  </h3>
                  
                  {item.type !== 'secure_note' && (
                    <div style={{ marginBottom: '0.3rem', display: 'flex', alignItems: 'baseline' }}>
                      <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>账号:</span>
                      <span style={{ fontSize: '0.9rem' }}>{item.username || '无账号信息'}</span>
                    </div>
                  )}
                  
                  {revealedId === item.id && (
                    <div style={{ marginBottom: '0.5rem', padding: '0.5rem', background: 'rgba(0,0,0,0.2)', borderRadius: '6px', border: '1px solid rgba(16, 185, 129, 0.2)' }}>
                      {item.type !== 'passkey' && item.type !== 'secure_note' && (
                        <div style={{ marginBottom: '0.3rem', display: 'flex', alignItems: 'center' }}>
                          <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>密码:</span>
                          <div style={{ fontFamily: 'monospace', color: '#10b981', fontSize: '0.9rem', background: 'rgba(16, 185, 129, 0.1)', padding: '0.1rem 0.5rem', borderRadius: '4px' }}>
                            {item.password}
                          </div>
                        </div>
                      )}
                      
                      {(!item.type || item.type === 'password') && item.totpSecret && (
                        <div style={{ marginBottom: '0.3rem', display: 'flex', alignItems: 'center' }}>
                          <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>2FA 密钥:</span>
                          <div style={{ fontFamily: 'monospace', color: '#10b981', fontSize: '0.8rem', background: 'rgba(16, 185, 129, 0.1)', padding: '0.1rem 0.5rem', borderRadius: '4px', wordBreak: 'break-all' }}>
                            {item.totpSecret}
                          </div>
                        </div>
                      )}
                      
                      {item.type === 'passkey' && item.passkey && (
                        <div style={{ display: 'flex', flexDirection: 'column', gap: '0.3rem' }}>
                          <div style={{ display: 'flex', alignItems: 'center' }}>
                            <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>凭证 ID:</span>
                            <div style={{ fontFamily: 'monospace', color: '#10b981', fontSize: '0.7rem', background: 'rgba(16, 185, 129, 0.1)', padding: '0.1rem 0.5rem', borderRadius: '4px', wordBreak: 'break-all' }}>
                              {item.passkey.credentialId}
                            </div>
                          </div>
                          <div style={{ display: 'flex', alignItems: 'flex-start' }}>
                            <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0, marginTop: '2px' }}>私钥:</span>
                            <div style={{ fontFamily: 'monospace', color: '#10b981', fontSize: '0.65rem', background: 'rgba(16, 185, 129, 0.1)', padding: '0.2rem 0.5rem', borderRadius: '4px', wordBreak: 'break-all', maxHeight: '60px', overflowY: 'auto', flex: 1 }}>
                              {item.passkey.privateKey}
                            </div>
                          </div>
                        </div>
                      )}
                    </div>
                  )}
                  
                  {item.type === 'passkey' && item.passkey && (
                    <div style={{ marginBottom: '0.3rem', display: 'flex', alignItems: 'center' }}>
                      <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>Passkey:</span>
                      <div style={{ fontSize: '0.8rem', color: '#10b981', background: 'rgba(16, 185, 129, 0.1)', padding: '0.2rem 0.5rem', borderRadius: '4px', display: 'flex', alignItems: 'center', gap: '0.3rem' }}>
                        🛡️ {item.passkey.rpId} <span style={{ opacity: 0.6 }}>(ID: {item.passkey.credentialId.substring(0, 8)}...)</span>
                      </div>
                    </div>
                  )}
                  
                  {(!item.type || item.type === 'password') && item.totpSecret && (
                    <div style={{ marginBottom: '0.3rem', display: 'flex', alignItems: 'center' }}>
                      <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>2FA验证:</span>
                      <div style={{ marginTop: '-0.5rem' }}>
                        <TOTPDisplay secret={item.totpSecret} itemId={item.id} />
                      </div>
                    </div>
                  )}
                  

                  {item.tags && item.tags.length > 0 && (
                    <div style={{ display: 'flex', gap: '0.4rem', marginTop: '0.5rem', flexWrap: 'wrap', alignItems: 'center' }}>
                      <span style={{ fontSize: '0.75rem', color: 'var(--text-secondary)', width: '60px', flexShrink: 0 }}>标签:</span>
                      {item.tags.map(tag => (
                        <span key={tag} style={{ fontSize: '0.75rem', background: 'rgba(255,255,255,0.1)', padding: '0.1rem 0.4rem', borderRadius: '4px', color: 'var(--text-secondary)' }}>#{tag}</span>
                      ))}
                    </div>
                  )}
                </div>
                
                <div className="card-actions">
                  <button 
                    className={`action-icon-btn ${item.isFavorite ? 'favorite-active' : ''}`} 
                    title={item.isFavorite ? "取消收藏" : "加入收藏"}
                    onClick={() => toggleFavorite(item)}
                    style={{ color: item.isFavorite ? '#fbbf24' : 'inherit' }}
                  >
                    {item.isFavorite ? '⭐' : '☆'}
                  </button>
                  <div className="action-divider"></div>
                  <button 
                    className="action-icon-btn" 
                    title="快捷查看密码"
                    onClick={() => handleReveal(item.id)}
                  >
                    👁️
                  </button>
                  <button 
                    className="action-icon-btn" 
                    title="复制账号"
                    onClick={() => handleCopy(item.id, item.username, 'username')}
                  >
                    {copiedId?.id === item.id && copiedId.type === 'username' ? '✔️' : '👤'}
                  </button>
                  <button 
                    className="action-icon-btn" 
                    title="复制密码"
                    onClick={() => handleCopy(item.id, item.password, 'password')}
                  >
                    {copiedId?.id === item.id && copiedId.type === 'password' ? '✔️' : '🔑'}
                  </button>
                  <div className="action-divider"></div>
                  <button className="action-icon-btn edit-btn" title="编辑" onClick={() => handleEditClick(item)}>✏️</button>
                  <button className="action-icon-btn delete-btn" title="删除" onClick={() => handleDelete(item.id)}>🗑️</button>
                </div>
              </div>
            ))
          )}
        </div>
      )}
      
      {deleteConfirmId && (
        <div style={{
          position: 'fixed',
          top: 0, left: 0, right: 0, bottom: 0,
          background: 'rgba(0,0,0,0.5)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          zIndex: 1000
        }}>
          <div className="glass-panel" style={{ padding: '2rem', maxWidth: '300px', textAlign: 'center' }}>
            <h3 style={{ margin: '0 0 1rem 0' }}>确认删除</h3>
            <p style={{ margin: '0 0 1.5rem 0', color: '#cbd5e1' }}>您确定要删除此项吗？删除后将无法恢复。</p>
            <div style={{ display: 'flex', gap: '1rem', justifyContent: 'center' }}>
              <button 
                onClick={cancelDelete}
                style={{ padding: '0.5rem 1rem', background: 'rgba(255,255,255,0.1)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                取消
              </button>
              <button 
                onClick={confirmDelete}
                style={{ padding: '0.5rem 1rem', background: 'rgba(239, 68, 68, 0.8)', border: 'none', borderRadius: '6px', color: 'white', cursor: 'pointer' }}
              >
                删除
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
