import { useState, useEffect, useRef } from 'react';
import { GetPasswords, UpdatePassword, ClearClipboard } from '../../wailsjs/go/main/App';
import { core } from '../../wailsjs/go/models';
import TOTPDisplay from './TOTPDisplay';

export default function FavoritesView() {
  const [passwords, setPasswords] = useState<core.PasswordItem[]>([]);
  const [copiedId, setCopiedId] = useState<{ id: string, type: 'username' | 'password' } | null>(null);
  
  // Reveal state
  const [revealedId, setRevealedId] = useState<string | null>(null);

  useEffect(() => {
    loadPasswords();
  }, []);

  const loadPasswords = async () => {
    try {
      const items = await GetPasswords();
      setPasswords((items || []).filter(p => p.isFavorite));
    } catch (err) {
      console.error("Failed to load passwords:", err);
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

  const toggleFavorite = async (item: core.PasswordItem) => {
    try {
      const updatedItem = new core.PasswordItem({
        ...item,
        isFavorite: !item.isFavorite
      });
      await UpdatePassword(updatedItem);
      // Remove from view immediately since it's no longer a favorite
      setPasswords(passwords.filter(p => p.id !== item.id));
    } catch (err) {
      console.error("Failed to toggle favorite:", err);
    }
  };

  const handleReveal = (id: string) => {
    setRevealedId(id);
    setTimeout(() => {
      setRevealedId(null);
    }, 3000);
  };

  return (
    <div className="view-container">
      <div className="view-header">
        <h2 style={{ fontSize: '1.5rem', fontWeight: 600 }}>⭐ 收藏</h2>
      </div>

      <div className="password-list">
        {passwords.length === 0 ? (
          <div className="empty-state">
            还没有收藏任何密码。<br/>
            在“全部密码”列表中点击星星即可将高频密码固定在此处。
          </div>
        ) : (
          passwords.map((item) => (
            <div key={item.id} className="password-card glass-panel">
              <div className="card-info">
                <h3 style={{ display: 'flex', alignItems: 'center', gap: '0.5rem' }}>
                  <span style={{ fontSize: '1.2rem' }}>
                    {(!item.type || item.type === 'password') && '🔑'}
                    {item.type === 'secure_note' && '📝'}
                    {item.type === 'credit_card' && '💳'}
                  </span>
                  {item.title}
                </h3>
                {item.type !== 'secure_note' && <p>{item.username || '无账号信息'}</p>}
                {revealedId === item.id && (
                  <div style={{ marginTop: '0.4rem', fontFamily: 'monospace', color: '#10b981', fontSize: '0.9rem', background: 'rgba(16, 185, 129, 0.1)', padding: '0.2rem 0.5rem', borderRadius: '4px', display: 'inline-block' }}>
                    {item.password}
                  </div>
                )}
                {(!item.type || item.type === 'password') && item.totpSecret && <TOTPDisplay secret={item.totpSecret} itemId={item.id} />}
                {item.tags && item.tags.length > 0 && (
                  <div style={{ display: 'flex', gap: '0.4rem', marginTop: '0.5rem', flexWrap: 'wrap' }}>
                    {item.tags.map(tag => (
                      <span key={tag} style={{ fontSize: '0.75rem', background: 'rgba(255,255,255,0.1)', padding: '0.1rem 0.4rem', borderRadius: '4px', color: 'var(--text-secondary)' }}>#{tag}</span>
                    ))}
                  </div>
                )}
              </div>
              
              <div className="card-actions">
                <button 
                  className="action-icon-btn favorite-active" 
                  title="取消收藏"
                  onClick={() => toggleFavorite(item)}
                  style={{ color: '#fbbf24' }}
                >
                  ⭐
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
              </div>
            </div>
          ))
        )}
      </div>
    </div>
  );
}
