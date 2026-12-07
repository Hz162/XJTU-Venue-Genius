#include "my_application.h"

#include <flutter_linux/flutter_linux.h>
#ifdef GDK_WINDOWING_X11
#include <gdk/gdkx.h>
#endif

#include "flutter/generated_plugin_registrant.h"

struct _MyApplication {
  GtkApplication parent_instance;
  char** dart_entrypoint_arguments;
  FlMethodChannel* ime_channel;
  GtkWindow* window;
};

static char* saved_layout = NULL;

G_DEFINE_TYPE(MyApplication, my_application, GTK_TYPE_APPLICATION)

GtkWindow* my_application_get_window(MyApplication* self) {
  return self->window;
}

static void first_frame_cb(MyApplication* self, FlView* view) {
  gtk_widget_show(gtk_widget_get_toplevel(GTK_WIDGET(view)));
}

static void spawn_setxkbmap(const char* layout) {
  if (!layout || layout[0] == '\0') return;
  gchar* argv[] = {
      const_cast<gchar*>("setxkbmap"),
      const_cast<gchar*>(layout),
      NULL,
  };
  g_spawn_async(NULL, argv, NULL,
                static_cast<GSpawnFlags>(G_SPAWN_SEARCH_PATH |
                                         G_SPAWN_STDOUT_TO_DEV_NULL |
                                         G_SPAWN_STDERR_TO_DEV_NULL),
                NULL, NULL, NULL, NULL);
}

static void ime_switch_to_english() {
  spawn_setxkbmap("us");
}

static gboolean clear_keep_above_cb(gpointer user_data) {
  MyApplication* self = MY_APPLICATION(user_data);
  if (self && self->window) {
    gtk_window_set_keep_above(self->window, FALSE);
    gtk_window_set_urgency_hint(self->window, FALSE);
  }
  return G_SOURCE_REMOVE;
}

static void play_linux_alert_sound() {
  gboolean spawned = FALSE;
  g_autofree gchar* canberra = g_find_program_in_path("canberra-gtk-play");
  if (canberra != NULL) {
    gchar* argv[] = {
        canberra,
        const_cast<gchar*>("-i"),
        const_cast<gchar*>("bell"),
        NULL,
    };
    spawned = g_spawn_async(
        NULL, argv, NULL,
        static_cast<GSpawnFlags>(G_SPAWN_STDOUT_TO_DEV_NULL |
                                 G_SPAWN_STDERR_TO_DEV_NULL),
        NULL, NULL, NULL, NULL);
  }
  if (!spawned) {
    g_autofree gchar* paplay = g_find_program_in_path("paplay");
    const gchar* sound_file = "/usr/share/sounds/freedesktop/stereo/bell.oga";
    if (paplay != NULL && g_file_test(sound_file, G_FILE_TEST_EXISTS)) {
      gchar* argv[] = {
          paplay,
          const_cast<gchar*>(sound_file),
          NULL,
      };
      spawned = g_spawn_async(
          NULL, argv, NULL,
          static_cast<GSpawnFlags>(G_SPAWN_STDOUT_TO_DEV_NULL |
                                   G_SPAWN_STDERR_TO_DEV_NULL),
          NULL, NULL, NULL, NULL);
    }
  }
  if (!spawned) {
    GdkDisplay* display = gdk_display_get_default();
    if (display) {
      gdk_display_beep(display);
    }
  }
}

static gboolean on_window_focus_out(GtkWidget* widget, GdkEventFocus* event,
                                     gpointer user_data) {
  if (saved_layout && saved_layout[0] != '\0') {
    spawn_setxkbmap(saved_layout);
  }
  return FALSE;
}

static gboolean on_window_focus_in(GtkWidget* widget, GdkEventFocus* event,
                                    gpointer user_data) {
  if (saved_layout && saved_layout[0] != '\0') {
    ime_switch_to_english();
  }
  return FALSE;
}

static void respond_success(FlMethodCall* method_call) {
  g_autoptr(FlValue) result = fl_value_new_bool(TRUE);
  g_autoptr(FlMethodResponse) response = FL_METHOD_RESPONSE(
      fl_method_success_response_new(result));
  g_autoptr(GError) error = NULL;
  if (!fl_method_call_respond(method_call, response, &error)) {
    g_warning("Failed to respond: %s", error->message);
  }
}

static void respond_not_implemented(FlMethodCall* method_call) {
  g_autoptr(FlMethodResponse) response = FL_METHOD_RESPONSE(
      fl_method_not_implemented_response_new());
  g_autoptr(GError) error = NULL;
  if (!fl_method_call_respond(method_call, response, &error)) {
    g_warning("Failed to respond: %s", error->message);
  }
}

static void ime_method_call_handler(FlMethodChannel* channel,
                                     FlMethodCall* method_call,
                                     gpointer user_data) {
  MyApplication* self = MY_APPLICATION(user_data);
  GtkWindow* window = self->window;
  const gchar* method = fl_method_call_get_name(method_call);

  if (g_strcmp0(method, "saveCurrentIme") == 0) {
    g_free(saved_layout);
    saved_layout = NULL;
    gchar* argv[] = {
        const_cast<gchar*>("setxkbmap"),
        const_cast<gchar*>("-query"),
        NULL,
    };
    gchar* stdout_buf = NULL;
    if (g_spawn_sync(NULL, argv, NULL, G_SPAWN_SEARCH_PATH, NULL, NULL,
                     &stdout_buf, NULL, NULL, NULL) &&
        stdout_buf != NULL) {
      gchar** lines = g_strsplit(stdout_buf, "\n", -1);
      for (int i = 0; lines && lines[i] != NULL; i++) {
        if (g_str_has_prefix(lines[i], "layout:")) {
          gchar* val = g_strstrip(lines[i] + 7);
          if (val[0] != '\0') {
            saved_layout = g_strdup(val);
          }
          break;
        }
      }
      g_strfreev(lines);
      g_free(stdout_buf);
    }
    respond_success(method_call);
  } else if (g_strcmp0(method, "switchToEnglish") == 0) {
    ime_switch_to_english();
    respond_success(method_call);
  } else if (g_strcmp0(method, "restoreIme") == 0) {
    if (saved_layout && saved_layout[0] != '\0') {
      spawn_setxkbmap(saved_layout);
    }
    g_free(saved_layout);
    saved_layout = NULL;
    respond_success(method_call);
  } else if (g_strcmp0(method, "windowMinimize") == 0) {
    if (window) gtk_window_iconify(window);
    respond_success(method_call);
  } else if (g_strcmp0(method, "windowMaximize") == 0) {
    if (window) {
      if (gtk_window_is_maximized(window)) {
        gtk_window_unmaximize(window);
      } else {
        gtk_window_maximize(window);
      }
    }
    respond_success(method_call);
  } else if (g_strcmp0(method, "windowClose") == 0) {
    if (window) gtk_window_close(window);
    respond_success(method_call);
  } else if (g_strcmp0(method, "windowDrag") == 0) {
    if (window) {
      GdkDisplay* display = gtk_widget_get_display(GTK_WIDGET(window));
      GdkSeat* seat = display ? gdk_display_get_default_seat(display) : NULL;
      GdkDevice* pointer = seat ? gdk_seat_get_pointer(seat) : NULL;
      gint root_x = 0, root_y = 0;
      if (pointer) {
        gdk_device_get_position(pointer, NULL, &root_x, &root_y);
      }
      gtk_window_begin_move_drag(window, 1, root_x, root_y, GDK_CURRENT_TIME);
    }
    respond_success(method_call);
  } else if (g_strcmp0(method, "windowBringToFront") == 0) {
    if (window) {
      gtk_window_deiconify(window);
      gtk_window_set_urgency_hint(window, TRUE);
      gtk_window_set_keep_above(window, TRUE);
      gtk_window_present_with_time(window, GDK_CURRENT_TIME);
      g_timeout_add(250, clear_keep_above_cb, self);
    }
    respond_success(method_call);
  } else if (g_strcmp0(method, "playAlertSound") == 0) {
    play_linux_alert_sound();
    respond_success(method_call);
  } else if (g_strcmp0(method, "openExternalUrl") == 0) {
    FlValue* args = fl_method_call_get_args(method_call);
    if (args && fl_value_get_type(args) == FL_VALUE_TYPE_MAP) {
      FlValue* url_val = fl_value_lookup_string(args, "url");
      if (url_val && fl_value_get_type(url_val) == FL_VALUE_TYPE_STRING) {
        const gchar* uri = fl_value_get_string(url_val);
        gtk_show_uri_on_window(window, uri, GDK_CURRENT_TIME, NULL);
      }
    }
    respond_success(method_call);
  } else {
    respond_not_implemented(method_call);
  }
}

static void my_application_activate(GApplication* application) {
  MyApplication* self = MY_APPLICATION(application);
  GtkWindow* window =
      GTK_WINDOW(gtk_application_window_new(GTK_APPLICATION(application)));

  self->window = window;

  gtk_window_set_decorated(window, FALSE);
  gtk_window_set_title(window, "");
  gtk_window_set_default_size(window, 1280, 720);

  g_signal_connect(window, "focus-out-event", G_CALLBACK(on_window_focus_out), NULL);
  g_signal_connect(window, "focus-in-event", G_CALLBACK(on_window_focus_in), NULL);

  g_autoptr(FlDartProject) project = fl_dart_project_new();
  fl_dart_project_set_dart_entrypoint_arguments(
      project, self->dart_entrypoint_arguments);

  FlView* view = fl_view_new(project);
  GdkRGBA background_color;
  gdk_rgba_parse(&background_color, "#F1F5F9");
  fl_view_set_background_color(view, &background_color);
  gtk_widget_show(GTK_WIDGET(view));
  gtk_container_add(GTK_CONTAINER(window), GTK_WIDGET(view));

  g_signal_connect_swapped(view, "first-frame", G_CALLBACK(first_frame_cb),
                           self);
  gtk_widget_realize(GTK_WIDGET(view));

  fl_register_plugins(FL_PLUGIN_REGISTRY(view));

  FlBinaryMessenger* messenger =
      fl_engine_get_binary_messenger(fl_view_get_engine(view));
  g_autoptr(FlStandardMethodCodec) codec = fl_standard_method_codec_new();
  self->ime_channel = fl_method_channel_new(
      messenger, "com.xjtu.venue/native", FL_METHOD_CODEC(codec));
  fl_method_channel_set_method_call_handler(
      self->ime_channel, ime_method_call_handler, self, NULL);

  gtk_widget_grab_focus(GTK_WIDGET(view));
}

static gboolean my_application_local_command_line(GApplication* application,
                                                  gchar*** arguments,
                                                  int* exit_status) {
  MyApplication* self = MY_APPLICATION(application);
  self->dart_entrypoint_arguments = g_strdupv(*arguments + 1);

  g_autoptr(GError) error = nullptr;
  if (!g_application_register(application, nullptr, &error)) {
    g_warning("Failed to register: %s", error->message);
    *exit_status = 1;
    return TRUE;
  }

  g_application_activate(application);
  *exit_status = 0;

  return TRUE;
}

static void my_application_startup(GApplication* application) {
  G_APPLICATION_CLASS(my_application_parent_class)->startup(application);
}

static void my_application_shutdown(GApplication* application) {
  G_APPLICATION_CLASS(my_application_parent_class)->shutdown(application);
}

static void my_application_dispose(GObject* object) {
  MyApplication* self = MY_APPLICATION(object);
  g_clear_pointer(&self->dart_entrypoint_arguments, g_strfreev);
  g_clear_object(&self->ime_channel);
  G_OBJECT_CLASS(my_application_parent_class)->dispose(object);
}

static void my_application_class_init(MyApplicationClass* klass) {
  G_APPLICATION_CLASS(klass)->activate = my_application_activate;
  G_APPLICATION_CLASS(klass)->local_command_line =
      my_application_local_command_line;
  G_APPLICATION_CLASS(klass)->startup = my_application_startup;
  G_APPLICATION_CLASS(klass)->shutdown = my_application_shutdown;
  G_OBJECT_CLASS(klass)->dispose = my_application_dispose;
}

static void my_application_init(MyApplication* self) {}

MyApplication* my_application_new() {
  g_set_prgname(APPLICATION_ID);

  return MY_APPLICATION(g_object_new(my_application_get_type(),
                                     "application-id", APPLICATION_ID, "flags",
                                     G_APPLICATION_NON_UNIQUE, nullptr));
}
