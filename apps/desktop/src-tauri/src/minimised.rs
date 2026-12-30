// WebView2 does not notice that its window is minimised. Unless it is told, it
// goes on drawing what nobody sees and keeps all the memory it needs for that.

use std::sync::atomic::{AtomicBool, Ordering};

use tauri::Manager;
use webview2_com::Microsoft::Web::WebView2::Win32::{
    COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW, COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL,
    ICoreWebView2_19,
};
use windows_core::Interface;

static MINIMISED: AtomicBool = AtomicBool::new(false);

pub fn follow(window: &tauri::Window) {
    let Ok(now) = window.is_minimized() else {
        return;
    };
    if MINIMISED.swap(now, Ordering::Relaxed) == now {
        return;
    }
    let Some(webview) = window.get_webview_window(window.label()) else {
        return;
    };
    // Failing to save memory is no reason to bother anyone.
    let _ = webview.with_webview(move |webview| unsafe {
        let controller = webview.controller();
        let _ = controller.SetIsVisible(!now);
        // Versions of the runtime before 2023 do not know this.
        if let Ok(core) = controller
            .CoreWebView2()
            .and_then(|c| c.cast::<ICoreWebView2_19>())
        {
            let _ = core.SetMemoryUsageTargetLevel(if now {
                COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_LOW
            } else {
                COREWEBVIEW2_MEMORY_USAGE_TARGET_LEVEL_NORMAL
            });
        }
    });
}
