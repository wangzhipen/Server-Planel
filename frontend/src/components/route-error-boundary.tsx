import { Component, type ErrorInfo, type ReactNode } from "react";
import { AlertTriangle, House, RefreshCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { bundleIsStale, reloadForNewVersion } from "@/lib/stale-bundle";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

interface RouteErrorBoundaryProps {
  children: ReactNode;
  title: string;
  description: string;
  reloadLabel: string;
  homeLabel: string;
  onHome: () => void;
}

interface RouteErrorBoundaryState {
  error: Error | null;
}

export class RouteErrorBoundary extends Component<
  RouteErrorBoundaryProps,
  RouteErrorBoundaryState
> {
  state: RouteErrorBoundaryState = { error: null };

  static getDerivedStateFromError(error: Error): RouteErrorBoundaryState {
    return { error };
  }

  componentDidCatch(_error: Error, _info: ErrorInfo) {
    // Keep stack traces out of the UI. The host application may attach a
    // privacy-reviewed reporter here without changing the recovery boundary.
    // A page that broke because the panel was upgraded underneath this tab
    // recovers by loading the new release.
    void bundleIsStale(true).then((stale) => {
      if (stale) reloadForNewVersion();
    });
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <Card data-testid="route-error" className="mx-auto my-12 max-w-2xl border-red-200 dark:border-red-900">
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <AlertTriangle className="h-5 w-5 text-red-600" />
            {this.props.title}
          </CardTitle>
          <CardDescription>{this.props.description}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Button onClick={() => window.location.reload()}>
            <RefreshCw className="h-4 w-4" />
            {this.props.reloadLabel}
          </Button>
          <Button variant="outline" onClick={this.props.onHome}>
            <House className="h-4 w-4" />
            {this.props.homeLabel}
          </Button>
        </CardContent>
      </Card>
    );
  }
}

// The route boundary keeps a page failure local.  This outer boundary is
// intentionally a separate named boundary so layout/header/provider render
// failures also have a recoverable UI.
export class AppErrorBoundary extends RouteErrorBoundary {}
