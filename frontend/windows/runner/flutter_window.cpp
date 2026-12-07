#include "flutter_window.h"

#include <optional>
#include <shellapi.h>
#include <string>

#include "flutter/generated_plugin_registrant.h"

FlutterWindow::FlutterWindow(const flutter::DartProject& project)
    : project_(project) {}

FlutterWindow::~FlutterWindow() {}

bool FlutterWindow::OnCreate() {
  if (!Win32Window::OnCreate()) {
    return false;
  }

  hwnd_ = GetHandle();

  RECT frame = GetClientArea();

  flutter_controller_ = std::make_unique<flutter::FlutterViewController>(
      frame.right - frame.left, frame.bottom - frame.top, project_);
  if (!flutter_controller_->engine() || !flutter_controller_->view()) {
    return false;
  }
  RegisterPlugins(flutter_controller_->engine());
  SetChildContent(flutter_controller_->view()->GetNativeWindow());

  ime_channel_ =
      std::make_unique<flutter::MethodChannel<flutter::EncodableValue>>(
          flutter_controller_->engine()->messenger(),
          "com.xjtu.venue/native",
          &flutter::StandardMethodCodec::GetInstance());

  ime_channel_->SetMethodCallHandler(
      [this](const flutter::MethodCall<flutter::EncodableValue>& call,
             std::unique_ptr<flutter::MethodResult<flutter::EncodableValue>>
                 result) {
        if (call.method_name() == "saveCurrentIme") {
          saved_layout_ = GetKeyboardLayout(0);
          result->Success();
        } else if (call.method_name() == "switchToEnglish") {
          if (english_layout_ == 0) {
            english_layout_ = LoadKeyboardLayoutW(L"00000409", KLF_ACTIVATE);
          }
          if (english_layout_ != nullptr) {
            ActivateKeyboardLayout(english_layout_, KLF_ACTIVATE);
            result->Success(flutter::EncodableValue(true));
          } else {
            result->Error("FAILED", "LoadKeyboardLayout failed");
          }
        } else if (call.method_name() == "restoreIme") {
          if (saved_layout_ != 0) {
            ActivateKeyboardLayout(saved_layout_, KLF_ACTIVATE);
            saved_layout_ = 0;
          }
          result->Success();
        } else if (call.method_name() == "windowMinimize") {
          ShowWindow(hwnd_, SW_MINIMIZE);
          result->Success();
        } else if (call.method_name() == "windowMaximize") {
          WINDOWPLACEMENT wp = {sizeof(wp)};
          GetWindowPlacement(hwnd_, &wp);
          ShowWindow(hwnd_, (wp.showCmd == SW_SHOWMAXIMIZED) ? SW_RESTORE : SW_SHOWMAXIMIZED);
          result->Success(flutter::EncodableValue(wp.showCmd != SW_SHOWMAXIMIZED));
        } else if (call.method_name() == "windowDrag") {
          ReleaseCapture();
          PostMessage(hwnd_, WM_NCLBUTTONDOWN, HTCAPTION, 0);
          result->Success();
        } else if (call.method_name() == "windowClose") {
          PostMessage(hwnd_, WM_CLOSE, 0, 0);
          result->Success();
        } else if (call.method_name() == "windowBringToFront") {
          if (IsIconic(hwnd_)) {
            ShowWindow(hwnd_, SW_RESTORE);
          } else {
            ShowWindow(hwnd_, SW_SHOW);
          }
          SetWindowPos(hwnd_, HWND_TOPMOST, 0, 0, 0, 0,
                       SWP_NOMOVE | SWP_NOSIZE | SWP_SHOWWINDOW);
          SetWindowPos(hwnd_, HWND_NOTOPMOST, 0, 0, 0, 0,
                       SWP_NOMOVE | SWP_NOSIZE | SWP_SHOWWINDOW);
          BringWindowToTop(hwnd_);
          SetForegroundWindow(hwnd_);
          SetFocus(hwnd_);
          if (GetForegroundWindow() != hwnd_) {
            FLASHWINFO fwi = {sizeof(fwi), hwnd_,
                              FLASHW_ALL | FLASHW_TIMERNOFG, 3, 0};
            FlashWindowEx(&fwi);
          }
          result->Success(flutter::EncodableValue(true));
        } else if (call.method_name() == "playAlertSound") {
          if (!MessageBeep(MB_ICONEXCLAMATION)) {
            MessageBeep(0xFFFFFFFF);
          }
          result->Success(flutter::EncodableValue(true));
        } else if (call.method_name() == "openExternalUrl") {
          const auto* args = std::get_if<flutter::EncodableMap>(call.arguments());
          std::string url_utf8;
          if (args) {
            auto it = args->find(flutter::EncodableValue("url"));
            if (it != args->end()) {
              if (const auto* s = std::get_if<std::string>(&it->second)) {
                url_utf8 = *s;
              }
            }
          }
          if (!url_utf8.empty()) {
            int wlen = MultiByteToWideChar(CP_UTF8, 0, url_utf8.c_str(), -1, nullptr, 0);
            if (wlen > 0) {
              std::wstring wurl(wlen, L'\0');
              MultiByteToWideChar(CP_UTF8, 0, url_utf8.c_str(), -1, wurl.data(), wlen);
              ShellExecuteW(nullptr, L"open", wurl.c_str(), nullptr, nullptr, SW_SHOWNORMAL);
            }
            result->Success(flutter::EncodableValue(true));
          } else {
            result->Error("INVALID_ARG", "url is empty");
          }
        } else {
          result->NotImplemented();
        }
      });

  SetWindowLongPtr(hwnd_, GWL_STYLE,
      GetWindowLongPtr(hwnd_, GWL_STYLE) & ~WS_CAPTION);
  SetWindowPos(hwnd_, nullptr, 0, 0, 0, 0,
      SWP_NOMOVE | SWP_NOSIZE | SWP_NOZORDER | SWP_FRAMECHANGED);

  flutter_controller_->engine()->SetNextFrameCallback([&]() {
    this->Show();
  });

  flutter_controller_->ForceRedraw();

  return true;
}

void FlutterWindow::OnDestroy() {
  if (flutter_controller_) {
    flutter_controller_ = nullptr;
  }

  Win32Window::OnDestroy();
}

LRESULT
FlutterWindow::MessageHandler(HWND hwnd, UINT const message,
                              WPARAM const wparam,
                              LPARAM const lparam) noexcept {
  if (hwnd_ == nullptr) {
    hwnd_ = hwnd;
  }

  if (message == WM_ACTIVATEAPP) {
    if (wparam == FALSE && saved_layout_ != 0) {
      ActivateKeyboardLayout(saved_layout_, KLF_ACTIVATE);
      sw_app_deactivate = true;
    } else if (wparam == TRUE && sw_app_deactivate) {
      sw_app_deactivate = false;
      if (english_layout_ != 0) {
        ActivateKeyboardLayout(english_layout_, KLF_ACTIVATE);
      }
    }
  }

  if (flutter_controller_) {
    std::optional<LRESULT> result =
        flutter_controller_->HandleTopLevelWindowProc(hwnd, message, wparam,
                                                      lparam);
    if (result) {
      return *result;
    }
  }

  switch (message) {
    case WM_FONTCHANGE:
      if (flutter_controller_ && flutter_controller_->engine()) {
        flutter_controller_->engine()->ReloadSystemFonts();
      }
      break;
  }

  return Win32Window::MessageHandler(hwnd, message, wparam, lparam);
}
